package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

// partner is the model of a discussion. It keeps what it is sent, and says what a
// test wants it to.
type partner struct {
	mu   sync.Mutex
	got  []model.Request
	says func(n int, q model.Request) (model.Response, error)
}

type partnerLine struct {
	model.Provider
	*partner
}

func (p partnerLine) Send(ctx context.Context, q model.Request) (model.Response, error) {
	httptrace.ContextClientTrace(ctx).GetConn("") // it is on its way, so the core lets go of its lock
	p.mu.Lock()
	defer p.mu.Unlock()
	p.got = append(p.got, q)
	if p.says != nil {
		return p.says(len(p.got), q)
	}
	one := int64(1)
	return model.Response{Text: "好的。", Model: "partner", RequestID: "synthetic-reply", Usage: &one}, nil
}

func (p *partner) sent() []model.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.got)
}

// talks is a lab with a model that may discuss at a level of disclosure.
type talks struct {
	*lab
	partner   *partner
	selection session.Selection
	task      string
}

func newTalks(t *testing.T, level string) *talks {
	t.Helper()
	l := &talks{lab: newLab(t), partner: &partner{}}
	id := l.pick(l.base, "base")
	l.selection = session.Selection{ID: id, SHA256: digest(string(contents(t, l.work+"/selections/"+id+"/selection.json")))}
	must(t, os.WriteFile(l.tools+"/talk.json", []byte(`{"turns":[]}`), 0600))
	l.settings("talk", object{"provider": "fake", "model": policy.Model{Vendor: "synthetic", Name: "partner", Version: "1"}, "script": l.tools + "/talk.json"})
	l.attach()
	l.fps["talk"] = l.probe("talk")
	must(t, agent.PassTrial(l.desk.s, "talk", l.fps["talk"], "synthetic", "合成樣例"))
	l.prices(map[string]int64{"talk/model_call": 1, "helper/assist_code": 5, "yuki/yuki_delegate": 3})
	l.allow(level, "model_call", "read_summary", "read_excerpt", "propose")
	return l
}

func (l *talks) attach() {
	open := l.desk.Provider
	l.desk.Provider = func(s model.Settings) (model.Provider, error) {
		p, e := open(s)
		return partnerLine{p, l.partner}, e
	}
}
func (l *talks) restart() { l.Helper(); l.lab.restart(); l.attach() }

func (l *talks) allow(level string, actions ...string) {
	l.Helper()
	l.allowBut(level, nil, actions...)
}

// allowBut lets a test change each grant before it is published.
func (l *talks) allowBut(level string, edit func(*policy.Grant), actions ...string) {
	l.Helper()
	l.publish(func(p *policy.Policy) {
		p.Channels["talk"] = policy.Channel{Fingerprint: l.fps["talk"], Autonomy: "explore", Egress: level}
		for _, action := range actions {
			for _, x := range []policy.Object{{Study: "t01", BaseRunSHA256: l.sha, WallSeconds: 600}, {Study: "t01", BaseRunSHA256: l.sha, WallSeconds: 600, Selection: l.selection.ID, SelectionSHA256: l.selection.SHA256}} {
				g := policy.Grant{ID: "talk-" + action + "-" + map[bool]string{true: "any", false: "chosen"}[x.Selection == ""], Fingerprint: l.fps["talk"], Action: action, Object: x, ExpiresAt: time.Now().Add(time.Hour)}
				if edit != nil {
					edit(&g)
				}
				p.Grants = append(p.Grants, g)
			}
		}
	})
}

func (l *talks) about(kind, id string) agent.Material {
	return agent.Material{Kind: kind, Run: l.base, RunSHA256: l.sha, ID: id, Label: "合成" + kind}
}
func (l *talks) topic(id, question string, materials ...agent.Material) object {
	if materials == nil {
		materials = []agent.Material{l.about("coefficient", "x")}
	}
	return object{"request_id": id, "selection": l.selection, "channel": "talk", "materials": materials, "question": question, "by": "tester",
		"fields": object{"key": "comment_id", "account": "account", "text": "text", "label": "label", "relations": []string{"unit", "product", "month"}}}
}

type talkAnswer struct {
	Discussion discussionView
	MessageID  string `json:"message_id"`
	Error      problem
	Cause      string
	Latest     *agent.Materials
}

func (l *talks) talk(path string, in any) (x talkAnswer) {
	l.Helper()
	l.ask(path, in, &x)
	return x
}

// plainTask creates a task that is no discussion.
func (l *talks) plainTask(in object) string {
	l.Helper()
	var made struct {
		Copy agent.Copy `json:"visible_copy"`
		Task string     `json:"task_id"`
	}
	l.ask("tasks", in, &made)
	in["copy_sha256"] = made.Copy.SHA256
	l.ask("tasks", in, &made)
	return made.Task
}

// answered waits until the model has answered everything.
func (l *talks) answered(task string) (v discussionView) {
	l.Helper()
	for end := time.Now().Add(patience); ; time.Sleep(20 * time.Millisecond) {
		v = l.talk("discussions/"+task, nil).Discussion
		if v.State.State == "waiting" && !slices.ContainsFunc(v.Messages, func(m messageView) bool { return m.State == "queued" }) {
			return v
		}
		if s := v.State.State; time.Now().After(end) || s != "running" && s != "idle" && s != "waiting" {
			l.Fatal("no answer: ", string(encoded(v)))
		}
	}
}

func (l *talks) sends() (out []session.Event) {
	l.Helper()
	log, e := l.desk.site(record.Study{ID: "t01", Synthetic: true}).Events()
	must(l.T, e)
	for _, x := range log {
		if x.Type == "discuss_send" {
			out = append(out, x)
		}
	}
	return out
}

func TestDiscussion(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	in := l.topic("d1", "  这个系数稳不稳？ ")
	made := l.talk("discussions", in)
	task := made.Discussion.TaskID
	v := l.answered(task)
	if v.State.Waiting != "researcher_input" || len(v.Turns) != 1 || v.Turns[0].Text != "好的。" || v.Messages[0].State != "sent" || v.Messages[0].Turn != v.Turns[0].JobID || v.Messages[0].Text != "这个系数稳不稳？" || v.Messages[0].Request != nil {
		t.Fatal(string(encoded(v)))
	}
	if q := l.partner.sent()[0]; !strings.Contains(strings.Join(q.Messages, "\n"), "这个系数稳不稳？") || !strings.Contains(q.Messages[1], `"coefficient"`) {
		t.Fatal(q.Messages)
	}
	// Two messages with the same words are two messages.
	say := func(id string) object { return object{"request_id": id, "text": "再想想"} }
	for _, id := range []string{"m1", "m2"} {
		if got := l.talk("discussions/"+task+"/messages", say(id)); got.MessageID != id {
			t.Fatalf("%+v", got)
		}
		l.answered(task)
	}
	l.restart()
	before, calls := l.sends(), len(l.partner.sent())
	if len(before) != 3 || *before[1].Pos.Discussion.MessageID != "m1" || *before[2].Pos.Discussion.MessageID != "m2" || before[0].Pos.Discussion.TaskID != task {
		t.Fatalf("%+v", before)
	}
	// The window lost every answer and sends everything again, all at once.
	var group sync.WaitGroup
	for range 2 {
		for path, body := range map[string]object{"discussions": in, "discussions/" + task + "/messages": say("m1")} {
			group.Go(func() {
				if code, got := l.call(path, body); code != 200 {
					t.Error(code, string(got))
				}
			})
		}
	}
	group.Wait()
	v = l.talk("discussions/"+task, nil).Discussion
	if !reflect.DeepEqual(l.sends(), before) || len(l.partner.sent()) != calls || len(v.Messages) != 3 || len(v.Turns) != 3 {
		t.Fatal(string(encoded(v)), len(l.partner.sent()), calls)
	}
	other := say("m1")
	other["text"] = "别的话"
	l.refused(409, "conflict", "discussions/"+task+"/messages", other)
	other["request_id"] = "d1"
	l.refused(409, "conflict", "discussions/"+task+"/messages", other)
	l.refused(409, "conflict", "discussions", l.topic("d1", "别的问题"))
	l.refused(409, "discussion", "tasks/"+task+"/inputs", object{"request_id": "x1", "body": object{"text": "绕过去"}})
	if _, e := l.desk.AddInput(task, "x1", "绕过去"); !errors.Is(e, agent.ErrInvalid) {
		t.Fatal(e)
	}
	// A discussion that is damaged is no reason to hold back any other task.
	plain := object{"request_id": "t1", "channel": "talk", "study": "t01", "base_run": l.base, "goal": "核对", "by": "tester", "limits": object{"turns": 1}, "fields": in["fields"]}
	must(t, os.WriteFile(l.work+"/discussions/requests/broken.json", []byte("{"), 0600))
	l.ask("tasks/"+l.plainTask(plain)+"/inputs", object{"request_id": "x4", "body": object{"text": "补充"}}, nil)
	l.refused(409, "discussion", "tasks/"+task+"/inputs", object{"request_id": "x1", "body": object{"text": "绕过去"}})
	must(t, os.Remove(l.work+"/discussions/requests/broken.json"))
	l.refused(404, "not_found", "discussions/agent-none/messages", say("x2"))
	l.refused(400, "bad_request", "discussions/"+task+"/messages", object{"request_id": "x3", "text": " "})
	if len(l.sends()) != 3 {
		t.Fatal("a refused message is an activity")
	}

	var list struct{ Discussions []discussionLine }
	l.ask("discussions?study=t01&synthetic=true", nil, &list)
	if len(list.Discussions) != 1 || list.Discussions[0].TaskID != task || list.Discussions[0].Unsent != 0 {
		t.Fatalf("%+v", list)
	}
	l.ask("discussions?study=t01&synthetic=false", nil, &list)
	if len(list.Discussions) != 0 {
		t.Fatalf("%+v", list)
	}
	// The scene goes back to the discussion, and what is typed next is its draft.
	scene := unpack[sceneView](t, func() []byte { _, b := l.call(siteOf, nil); return b }())
	if p := scene.Restoration.Target.Pos; p == nil || p.Discussion == nil || p.Discussion.TaskID != task || len(scene.Breakpoints) != 1 || scene.Breakpoints[0].BPID != task {
		t.Fatal(string(encoded(scene)))
	}
}

// What the policy, a selection or a run no longer allows is kept and not sent. It
// goes out unchanged once that is possible, and nobody was more active meanwhile.
func TestUnsentMessages(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	unsent := func(path string, in any, cause string) talkAnswer {
		t.Helper()
		code, got := l.call(path, in)
		x := unpack[talkAnswer](t, got)
		if code != 409 || x.Error.Code != "unsent" || x.Cause != cause || !strings.Contains(x.Error.Message, "没有送出") || strings.Contains(x.Error.Message, "/") {
			t.Fatalf("%s: %d %s", path, code, got)
		}
		return x
	}
	last := func(v discussionView) messageView { return v.Messages[len(v.Messages)-1] }
	in := l.topic("d1", "这个系数稳不稳？")
	l.allow("none", "model_call", "read_summary")
	first := unsent("discussions", in, "unauthorized")
	if m := last(first.Discussion); m.State != "unsent" || !strings.Contains(first.Error.Message, m.Reason) || m.Text != "这个系数稳不稳？" || len(l.sends()) != 0 {
		t.Fatalf("%+v", m)
	}
	l.restart()
	task := first.Discussion.TaskID
	var list struct{ Discussions []discussionLine }
	l.ask("discussions?study=t01&synthetic=true", nil, &list)
	if len(list.Discussions) != 1 || list.Discussions[0].TaskID != task || list.Discussions[0].Unsent != 1 {
		t.Fatalf("%+v", list)
	}
	l.refused(409, "unsent", "discussions/"+task+"/messages", object{"request_id": "m0", "text": "等等"})
	l.allow("summary", "model_call", "read_summary")
	// A window that knows nothing sends what the workspace has.
	l.talk("discussions", last(l.talk("discussions/"+task, nil).Discussion).Request)
	l.answered(task)

	later := object{"request_id": "m1", "text": "再想想"}
	path := "discussions/" + task + "/messages"
	for name, x := range map[string]struct {
		cause       string
		close, open func()
	}{
		"no grant": {"unauthorized", func() { l.allow("summary", "read_summary") }, func() { l.allow("summary", "model_call", "read_summary") }},
		"no level": {"unauthorized", func() { l.allow("none", "model_call") }, func() { l.allow("summary", "model_call", "read_summary") }},
		"run gone": {"material_changed", func() { must(t, os.Rename(filepath.Join(l.runs, l.other), filepath.Join(l.runs, "away"))) }, func() { must(t, os.Rename(filepath.Join(l.runs, "away"), filepath.Join(l.runs, l.other))) }},
	} {
		later["request_id"] = "m-" + strings.ReplaceAll(name, " ", "-")
		if name == "run gone" {
			more := []agent.Material{l.about("coefficient", "x"), l.about("coefficient", "x")}
			more[1].Run, more[1].RunSHA256 = l.other, runDigest(t, l.runs, l.other)
			l.talk(path, object{"request_id": "more", "text": "加一份", "materials": more, "materials_base": 1})
			l.answered(task)
		}
		x.close()
		calls := len(l.partner.sent())
		got := unsent(path, later, x.cause)
		events := l.sends()
		l.restart()
		unsent(path, later, x.cause)
		seen := last(l.talk("discussions/"+task, nil).Discussion)
		if seen.State != "unsent" || seen.Text != "再想想" || !strings.Contains(got.Error.Message, seen.Reason) || len(l.partner.sent()) != calls || !reflect.DeepEqual(l.sends(), events) {
			t.Fatalf("%s: %+v", name, seen)
		}
		x.open()
		l.talk(path, seen.Request)
		if m := last(l.answered(task)); m.State != "sent" || len(l.partner.sent()) != calls+1 || !reflect.DeepEqual(l.sends(), events) {
			t.Fatalf("%s: %+v", name, m)
		}
	}
}

// genuine archives a run of the real study that has the name of the synthetic one.
func genuine(t *testing.T, runs string) string {
	t.Helper()
	dir := t.TempDir()
	must(t, os.CopyFS(dir, os.DirFS("../../examples/p02-three-maps/t01")))
	manifest, declaration := dir+"/base.manifest.json", dir+"/base.lineage.json"
	says := bytes.Replace(contents(t, declaration), []byte(`"synthetic": true`), []byte(`"synthetic": false`), 1)
	must(t, os.WriteFile(declaration, says, 0600))
	m := unpack[map[string]any](t, contents(t, manifest))
	m["synthetic"] = false
	for _, f := range m["files"].([]any) {
		if f := f.(map[string]any); f["path"] == "base.lineage.json" {
			f["sha256"] = digest(string(says))
		}
	}
	must(t, os.WriteFile(manifest, raw(t, m), 0600))
	sum, e := baseline.Digest(manifest)
	must(t, e)
	m["confirmation"].(map[string]any)["digest"] = sum
	must(t, os.WriteFile(manifest, raw(t, m), 0600))
	line, code, e := baseline.Run(manifest, runs)
	if must(t, e); code != 0 {
		t.Fatal(line)
	}
	return strings.Fields(line)[1]
}

// Nothing is kept of a discussion that is not about what the researcher sees.
func TestRefusedTopics(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	run := genuine(t, l.runs)
	for name, x := range map[string]struct {
		status int
		code   string
		edit   func(object)
	}{
		"other selection": {409, "selection_changed", func(in object) {
			in["selection"] = session.Selection{ID: l.selection.ID, SHA256: strings.Repeat("0", 64)}
		}},
		"no selection": {404, "not_found", func(in object) {
			in["selection"] = session.Selection{ID: "sel-" + strings.Repeat("0", 32), SHA256: l.selection.SHA256}
		}},
		"other program":  {409, "executor_changed", func(in object) { in["executor"] = strings.Repeat("0", 64) }},
		"no materials":   {400, "bad_request", func(in object) { in["materials"] = []any{} }},
		"unknown kind":   {400, "bad_request", func(in object) { in["materials"] = []agent.Material{l.about("rumour", "x")} }},
		"unknown record": {409, "material_changed", func(in object) { in["materials"] = []agent.Material{l.about("record", "nobody")} }},
		"other digest": {409, "material_changed", func(in object) {
			m := l.about("record", "c00650")
			m.SHA256 = strings.Repeat("0", 64)
			in["materials"] = []agent.Material{m}
		}},
		"other run digest": {409, "material_changed", func(in object) {
			m := l.about("record", "c00650")
			m.RunSHA256 = strings.Repeat("0", 64)
			in["materials"] = []agent.Material{m}
		}},
		"too long": {400, "bad_request", func(in object) {
			m := l.about("record", "c00650")
			m.End = 1000000
			in["materials"] = []agent.Material{m}
		}},
		"study of the same name": {400, "bad_request", func(in object) {
			m := l.about("record", "c00650")
			m.Run, m.RunSHA256 = run, runDigest(t, l.runs, run)
			in["materials"] = []agent.Material{m}
		}},
		"no question": {400, "bad_request", func(in object) { in["question"] = " " }},
		"nobody":      {400, "bad_request", func(in object) { in["by"] = " " }},
	} {
		in := l.topic("bad", "这个系数稳不稳？")
		x.edit(in)
		if code, got := l.call("discussions", in); code != x.status || !strings.Contains(string(got), `"`+x.code+`"`) || strings.Contains(string(got), l.runs) {
			t.Errorf("%s: %d %s", name, code, got)
		}
		if _, e := os.Lstat(l.work + "/discussions"); !errors.Is(e, os.ErrNotExist) {
			t.Fatal(name, "was kept", e)
		}
	}
	// A selection that does not say which study it is from belongs to neither.
	file := l.work + "/selections/" + l.selection.ID + "/selection.json"
	mute := unpack[object](t, contents(t, file))
	delete(mute, "synthetic")
	must(t, os.WriteFile(file, raw(t, mute), 0600))
	in := l.topic("bad", "这个系数稳不稳？")
	in["selection"] = session.Selection{ID: l.selection.ID, SHA256: digest(string(raw(t, mute)))}
	l.refused(409, "damaged", "discussions", in)
	if _, _, e := l.desk.picks.load(l.selection.ID); !errors.Is(e, errDamaged) {
		t.Error("the run of a real study would not contradict it:", e) // that of this one does
	}
	if _, e := os.Lstat(l.work + "/discussions"); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("kept", e)
	}
}

// What was confirmed for one program is not given to another one behind the same
// channel. A window that does not say what it saw gets the answer of before.
func TestOtherProgram(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	kinds := map[string]struct {
		path string
		body object
	}{
		"task":       {"tasks", object{"request_id": "t1", "channel": "talk", "study": "t01", "base_run": l.base, "goal": "核对", "by": "tester", "limits": object{"turns": 1}, "fields": l.topic("", "")["fields"]}},
		"capability": {"channels/talk/capability", object{"request_id": "c1", "body": object{"study": "t01", "base_run": l.base, "by": "tester", "fields": l.topic("", "")["fields"], "proposal": l.proposal("p1").ID, "sample": string(contents(t, "../../examples/p04-agents/capability/records.csv"))}}},
	}
	say := func(name, executor string) {
		in := kinds[name].body
		if in["body"] != nil {
			in = in["body"].(object)
		}
		in["executor"] = executor
	}
	for name, x := range kinds {
		say(name, strings.Repeat("0", 64))
		l.refused(409, "executor_changed", x.path, x.body)
		if len(l.partner.sent()) != 0 {
			t.Fatal(name, "was sent")
		}
	}
	for name, x := range kinds {
		for _, executor := range []string{"", l.fps["talk"]} {
			say(name, executor)
			if _, got := l.call(x.path, x.body); strings.Contains(string(got), "executor_changed") {
				t.Fatal(name, executor, string(got))
			}
		}
	}
}

// The credential of the channel gets into no file, wherever in a request it is.
func TestCredentialIsNotKept(t *testing.T) {
	t.Parallel()
	const key = `synthetic-"key"-0451`
	l := newTalks(t, "summary")
	must(t, os.WriteFile(l.tools+"/key", []byte(key+"\n"), 0600))
	l.settings("talk", object{"provider": "openai", "endpoint": "http://127.0.0.1:9", "model": policy.Model{Vendor: "synthetic", Name: "partner", Version: "1"}, "max_tokens": 500, "credential": object{"file": l.tools + "/key"}})
	l.fps["talk"] = l.probe("talk")
	must(t, agent.PassTrial(l.desk.s, "talk", l.fps["talk"], "synthetic", "合成樣例"))
	l.allow("summary", "model_call", "read_summary")
	refuse := func(name, path string, in object) {
		t.Helper()
		before := snapshot(t, l.work)
		code, got := l.call(path, in)
		if x := unpack[talkAnswer](t, got); code != 403 || x.Error.Code != "restricted" || !strings.Contains(x.Error.Message, "凭据") {
			t.Fatalf("%s: %d %s", name, code, got)
		}
		if !reflect.DeepEqual(snapshot(t, l.work), before) {
			t.Fatal(name, "left something in the workspace")
		}
	}
	labelled := l.about("coefficient", "x")
	labelled.Label = "用 " + key
	for name, edit := range map[string]func(object){
		"question": func(in object) { in["question"] = key },
		"by":       func(in object) { in["by"] = key },
		"label":    func(in object) { in["materials"] = []agent.Material{labelled} },
		"fields":   func(in object) { in["fields"].(object)["account"] = key },
		"executor": func(in object) { in["executor"] = key },
	} {
		in := l.topic("bad", "这个系数稳不稳？")
		edit(in)
		refuse(name, "discussions", in)
	}
	task := l.talk("discussions", l.topic("d1", "这个系数稳不稳？")).Discussion.TaskID
	l.answered(task)
	path := "discussions/" + task + "/messages"
	refuse("words", path, object{"request_id": "m1", "text": "用 " + key})
	refuse("later label", path, object{"request_id": "m1", "text": "看这份", "materials": []agent.Material{labelled}, "materials_base": 1})

	bp := unpack[sceneView](t, func() []byte { _, b := l.call(siteOf, nil); return b }()).Breakpoints[0]
	typed := func(text string) object {
		w := bp.Breakpoint
		w.Editor.Fields = map[string]json.RawMessage{"draft": encoded(text)}
		return unpack[object](t, raw(t, session.Write{BPID: bp.BPID, RequestID: "typed", BaseVersion: bp.Version, Breakpoint: w}))
	}
	refuse("draft", "session/t01/breakpoints?synthetic=true", typed(key))
	// A draft is not lost because the credential cannot be read now.
	must(t, os.Rename(l.tools+"/key", l.tools+"/away"))
	l.ask("session/t01/breakpoints?synthetic=true", typed("再想想"), nil)
	before := snapshot(t, l.work+"/discussions")
	if code, got := l.call(path, object{"request_id": "m2", "text": "再想想"}); code/100 == 2 || !reflect.DeepEqual(snapshot(t, l.work+"/discussions"), before) {
		t.Fatal(code, string(got))
	}
}

// Whether an unsent message can go out depends on its own materials, also if they
// were not written yet.
func TestUnsentWithNewMaterials(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	other := l.about("coefficient", "x")
	other.Run, other.RunSHA256 = l.other, runDigest(t, l.runs, l.other)
	mine := l.about("coefficient", "x")
	away := func(gone bool) {
		t.Helper()
		from, to := filepath.Join(l.runs, l.other), filepath.Join(l.runs, "away")
		if !gone {
			from, to = to, from
		}
		must(t, os.Rename(from, to))
	}
	cut := func(id string, base int, m agent.Material) object {
		t.Helper()
		in := object{"request_id": id, "text": "换一份材料", "materials": []agent.Material{m}, "materials_base": base}
		l.at("discussion-requested", func() error { return errors.New("合成中断") })
		if code, got := l.call("discussions/"+l.task+"/messages", in); code/100 == 2 {
			t.Fatal(string(got))
		}
		l.restart()
		return in
	}
	reason := func() string {
		t.Helper()
		v := l.talk("discussions/"+l.task, nil).Discussion
		m := v.Messages[len(v.Messages)-1]
		if m.State != "unsent" {
			t.Fatalf("%+v", m)
		}
		return m.Reason
	}
	l.task = l.talk("discussions", l.topic("d1", "这个系数稳不稳？", other)).Discussion.TaskID
	l.answered(l.task)
	in := cut("m1", 1, mine)
	away(true)
	if got := reason(); !strings.Contains(got, "可以再送一次") {
		t.Fatal(got)
	}
	l.talk("discussions/"+l.task+"/messages", in)
	l.answered(l.task)
	away(false)
	cut("m2", 2, other)
	away(true)
	if got := reason(); !strings.Contains(got, "材料") {
		t.Fatal(got)
	}
}

// Whatever is lost or broken of a discussion shows as damaged, never as new, unsent
// or as it was before. Nothing more is said in it, and the other one is still there.
func TestLostParts(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	task := l.talk("discussions", l.topic("d1", "这个系数稳不稳？")).Discussion.TaskID
	l.answered(task)
	path := "discussions/" + task + "/messages"
	l.talk(path, object{"request_id": "m1", "text": "只看这条", "materials": []agent.Material{l.about("record", "c00650")}, "materials_base": 1})
	l.answered(task)
	other := l.talk("discussions", l.topic("d2", "另一个问题")).Discussion.TaskID
	l.answered(other)
	type listed struct {
		Discussions []discussionLine
		Damaged     []damaged
	}
	list := func() (x listed) {
		t.Helper()
		l.ask("discussions?study=t01&synthetic=true", nil, &x)
		return x
	}
	if x := list(); len(x.Discussions) != 2 || x.Discussions[0].TaskID != other || len(x.Damaged) != 0 {
		t.Fatalf("%+v", x)
	}
	opened, said := "discussions/requests/d1.json", "discussions/"+task+"/messages/m1.json"
	without := func(name string, edit func(object)) func() {
		return func() {
			x := unpack[object](t, contents(t, l.work+"/"+name))
			edit(x)
			must(t, os.WriteFile(l.work+"/"+name, raw(t, x), 0600))
		}
	}
	gone := func(name string) func() { return func() { must(t, os.RemoveAll(l.work+"/"+name)) } }
	whole := t.TempDir()
	must(t, os.CopyFS(whole, os.DirFS(l.work)))
	calls, sends := len(l.partner.sent()), len(l.sends())
	for name, x := range map[string]struct {
		left int
		do   func()
	}{
		"opening":          {1, gone(opened)},
		"opening torn":     {1, func() { must(t, os.WriteFile(l.work+"/"+opened, []byte("{"), 0600)) }},
		"opening of whom":  {1, without(opened, func(x object) { delete(x["study"].(object), "synthetic") })},
		"opening of null":  {1, without(opened, func(x object) { x["pos"] = nil })},
		"request of null":  {1, without(opened, func(x object) { x["request"] = nil })},
		"last message":     {1, gone(said)},
		"message of null":  {1, without(said, func(x object) { x["materials"] = nil })},
		"last materials":   {1, gone("discussions/" + task + "/materials/v2.json")},
		"all materials":    {1, gone("discussions/" + task + "/materials")},
		"no items":         {1, without("discussions/"+task+"/materials/v2.json", func(x object) { x["items"] = nil })},
		"inputs":           {1, gone("tasks/" + task + "/agent-inputs.json")},
		"the task's model": {1, gone("tasks/" + task + "/agent.json")},
		"all discussions":  {0, gone("discussions")},
	} {
		code := "damaged"
		if name == "no items" {
			code = "unverified"
		}
		x.do()
		l.refused(409, code, "discussions/"+task, nil)
		l.refused(409, code, path, object{"request_id": "m2", "text": "继续"})
		if got := list(); len(got.Discussions) != x.left || x.left == 1 && got.Discussions[0].TaskID != other || len(got.Damaged) == 0 {
			t.Errorf("%s: %+v", name, got)
		} else if strings.HasPrefix(name, "opening ") && !slices.ContainsFunc(got.Damaged, func(x damaged) bool { return x.Name == "d1" }) {
			t.Errorf("%s: nobody says which file: %+v", name, got.Damaged)
		}
		// The task of a real study would not contradict it.
		if _, e := l.desk.remark(opened); name == "opening of whom" && !errors.Is(e, record.ErrDamaged) {
			t.Error("the kind of the study was guessed:", e)
		}
		if _, e := os.Lstat(l.work + "/discussions/" + task + "/messages/m2.json"); !errors.Is(e, os.ErrNotExist) {
			t.Error(name, "a message was kept", e)
		}
		for _, dir := range []string{"discussions", "tasks/" + task} {
			must(t, os.RemoveAll(l.work+"/"+dir))
			must(t, os.CopyFS(l.work+"/"+dir, os.DirFS(whole+"/"+dir)))
		}
	}
	if len(l.partner.sent()) != calls || len(l.sends()) != sends {
		t.Fatal("something was sent")
	}
	if x := list(); len(x.Discussions) != 2 || len(x.Damaged) != 0 {
		t.Fatalf("%+v", x)
	}
	// A tenth of a second comes before fifteen hundredths, though not as text.
	l.talk(path, object{"request_id": "m2", "text": "继续"})
	l.answered(task)
	for id, at := range map[string]string{"m1": "2031-01-02T03:04:05.1Z", "m2": "2031-01-02T03:04:05.15Z"} {
		without("discussions/"+task+"/messages/"+id+".json", func(x object) { x["at"] = at })()
	}
	without(opened, func(x object) { x["at"] = "2031-01-02T03:04:05.1Z" })()
	without("discussions/requests/d2.json", func(x object) { x["at"] = "2031-01-02T03:04:05.15Z" })()
	if v := l.talk("discussions/"+task, nil).Discussion; v.Messages[1].ID != "m1" || v.Messages[2].ID != "m2" {
		t.Fatal(string(encoded(v.Messages)))
	}
	if x := list(); x.Discussions[0].TaskID != other {
		t.Fatalf("%+v", x)
	}
}

// Materials have versions, and each can be compared with what the archive says.
func TestDiscussionMaterials(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	made := l.talk("discussions", l.topic("d1", "这个系数稳不稳？", l.about("coefficient", "x"), l.about("record", "c00650")))
	task := made.Discussion.TaskID
	l.answered(task)
	path := "discussions/" + task + "/messages"
	replace := func(id string, base int) object {
		return object{"request_id": id, "text": "只看这条", "materials": []agent.Material{l.about("record", "c00650")}, "materials_base": base}
	}
	l.talk(path, replace("m1", 1))
	v := l.answered(task)
	if len(v.Materials) != 2 || len(v.Materials[0].Items) != 2 || len(v.Materials[1].Items) != 1 || v.Messages[1].Materials != 2 || v.Turns[1].Shown.Materials != 2 {
		t.Fatal(string(encoded(v)))
	}
	code, got := l.call(path, replace("m2", 1))
	if x := unpack[talkAnswer](t, got); code != 409 || x.Error.Code != "conflict" || x.Latest == nil || x.Latest.Version != 2 {
		t.Fatal(code, string(got))
	}
	l.refused(400, "bad_request", path, replace("m2", 0))
	type compared struct {
		State    string
		Material agent.Kept
		Now      *agent.Kept
	}
	var x compared
	l.ask("discussions/"+task+"/materials?version=1&item=1", nil, &x)
	if text := []rune(x.Material.Content); x.State != "same" || len(text) == 0 || x.Material.SHA256 != digest(string(text)) {
		t.Fatalf("%+v", x)
	}
	must(t, os.Rename(filepath.Join(l.runs, l.base), filepath.Join(l.runs, "away")))
	l.ask("discussions/"+task+"/materials?version=1&item=1", nil, &x)
	if x.State != "missing" || x.Material.Content == "" {
		t.Fatalf("%+v", x)
	}
	must(t, os.Rename(filepath.Join(l.runs, "away"), filepath.Join(l.runs, l.base)))
	l.refused(404, "not_found", "discussions/"+task+"/materials?version=3&item=0", nil)
	l.refused(400, "bad_request", "discussions/"+task+"/materials?version=1", nil)
	// The archive says something else than it did then: both are shown, and no
	// other message goes out on it.
	file := l.work + "/" + agent.MaterialsFile(task, 2)
	was := unpack[agent.Materials](t, contents(t, file))
	was.Items[0].Content = "当时的合成原文"
	was.Items[0].SHA256 = digest(was.Items[0].Content)
	must(t, os.WriteFile(file, raw(t, was), 0600))
	l.ask("discussions/"+task+"/materials?version=2&item=0", nil, &x)
	if x.State != "changed" || x.Material.Content != "当时的合成原文" || x.Now == nil || x.Now.Content == x.Material.Content {
		t.Fatalf("%+v", x)
	}
	calls := len(l.partner.sent())
	l.refused(409, "unsent", path, object{"request_id": "m3", "text": "继续"})
	if len(l.partner.sent()) != calls {
		t.Fatal("sent on changed materials")
	}
}

// What changes after a message was taken, and before its turn leaves, still counts.
func TestChangedBeforeSending(t *testing.T) {
	t.Parallel()
	for name, x := range map[string]struct {
		point  string
		change func(l *talks) error
	}{
		"material": {"discussion-input", func(l *talks) error {
			list, e := filepath.Glob(l.work + "/discussions/agent-*/materials/v1.json")
			if e != nil || len(list) != 1 {
				return errors.New("no materials")
			}
			was := unpack[agent.Materials](l.T, contents(l.T, list[0]))
			was.Items[0].SHA256 = strings.Repeat("0", 64)
			return os.WriteFile(list[0], raw(l.T, was), 0600)
		}},
		"copy": {"turn-launch", func(l *talks) error {
			list, e := filepath.Glob(l.work + "/egress/full-*.json")
			if e != nil || len(list) != 1 {
				return errors.New("no copy")
			}
			return os.Remove(list[0])
		}},
		"level": {"turn-launch", func(l *talks) error {
			l.allow("summary", "model_call", "read_summary")
			return nil
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newTalks(t, "full")
			bad := make(chan error, 1)
			l.at(x.point, func() error { bad <- x.change(l); return nil })
			task := l.talk("discussions", l.topic("d1", "怎么看？")).Discussion.TaskID
			must(t, <-bad)
			l.until("a refusal", func() bool {
				s := l.look(task).State.State
				return s == "blocked" || s == "waiting" || s == "failed"
			})
			if s := l.look(task).State; s.State != "blocked" || len(l.partner.sent()) != 0 {
				t.Fatalf("%+v %d", s, len(l.partner.sent()))
			}
		})
	}
}

// The model gets what its level allows and nothing else. It is told how many
// materials it does not see, and so is the researcher, for every turn.
func TestDiscussionLevels(t *testing.T) {
	t.Parallel()
	for level, omitted := range map[string][]int{"summary": {1, 2, 3, 4, 5}, "excerpt": {2, 3, 4, 5}, "full": {3, 4, 5}} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()
			l := newTalks(t, level)
			run := lineage.Open(filepath.Join(l.runs, l.base))
			chosen, e := run.Record("c00650")
			must(t, e)
			other := ""
			for _, id := range []string{"c00001", "c00002", "c00651", "c00003"} {
				if r, e := run.Record(id); e == nil && r.Text != nil && len([]rune(*r.Text)) >= 8 && *r.Text != *chosen.Text {
					other = id
					break
				}
			}
			if other == "" {
				t.Fatal("no other record")
			}
			hidden, e := run.Record(other)
			must(t, e)
			node, edge := run.Declaration.Theory.Nodes[0], run.Declaration.Theory.Edges[0]
			part := l.about("record", "c00650")
			part.Start, part.End = 0, 1 // what the selection has of it
			quote, passage := l.quote()
			in := l.topic("d1", "这些合起来说明什么？", l.about("coefficient", "x"), part, l.about("record", other), l.about("variable", node.ID), l.about("relation", edge.ID), passage)
			task := l.talk("discussions", in).Discussion.TaskID
			l.answered(task)
			l.talk("discussions/"+task+"/messages", object{"request_id": "m1", "text": "再说一次"})
			v := l.answered(task)
			if len(v.Turns) != 2 {
				t.Fatal(string(encoded(v)))
			}
			for i, turn := range v.Turns {
				var out []int
				for _, x := range turn.Shown.Omitted {
					out = append(out, x.Item)
				}
				slices.Sort(out)
				if !slices.Equal(out, omitted) || turn.Shown.Level != level {
					t.Fatal(string(encoded(turn)))
				}
				// What the model received is what the ledger has, part by part.
				q := l.partner.sent()[i]
				ids := []string{turn.Egress}
				if turn.Shown.Copy != "" {
					ids = append(ids, turn.Shown.Copy)
				}
				if len(q.Messages) != 1+len(ids) || (level == "full") != (len(ids) == 2) {
					t.Fatal(len(q.Messages), ids)
				}
				for k, id := range ids {
					var sent struct {
						Record struct {
							Level  string
							Passed bool
						}
						Content string
					}
					l.ask("egress/"+id, nil, &sent)
					if !sent.Record.Passed || sent.Content != q.Messages[1+k] {
						t.Fatal(id, "is not what was sent")
					}
				}
				all := strings.Join(q.Messages, "\n")
				if strings.Count(q.Messages[0], "已省略（外发级别）") != len(omitted) {
					t.Fatal(q.Messages[0])
				}
				if strings.Contains(all, *hidden.Text) != (level == "full") || strings.Contains(all, node.Label) || strings.Contains(all, quote) || !strings.Contains(q.Messages[1], `"coefficient"`) || strings.Contains(q.Messages[1], `"excerpt"`) != (level == "excerpt") {
					t.Fatal(all)
				}
			}
		})
	}
}

// quote puts an article into the library and returns a passage of it.
func (l *talks) quote() (string, agent.Material) {
	l.Helper()
	const text = "合成文献里的一句话，只留在本机。"
	study, me := refs.Study{ID: "t01", Synthetic: true}, refs.Researcher()
	s := &library.Store{Journal: &refs.Journal{Root: l.desk.work}}
	sha, e := s.AddFile(study, me, []byte(text+"\n"))
	must(l.T, e)
	from, e := s.AddSource(study, me, library.SourceRequest{Head: library.Head{RequestID: "a1", ID: "article"}, Article: library.Article{Title: "合成", Edition: "other", File: library.File{SHA256: sha, Kind: "text"}}})
	must(l.T, e)
	o, e := s.AddPassage(study, me, library.PassageRequest{Head: library.Head{RequestID: "p1"}, Excerpt: library.Excerpt{Source: from.Ref, Loc: library.Loc{Page: 1, Paragraph: 1}, Quote: text, Span: library.Span{0, len([]rune(text))}}})
	must(l.T, e)
	return text, agent.Material{Kind: "excerpt", ID: o.Ref.ID, Version: o.Ref.Version, SHA256: o.Ref.SHA256, Label: "合成片段"}
}

// A turn at a lower level does not repeat what an earlier one saw at a higher one.
func TestLowerLevel(t *testing.T) {
	t.Parallel()
	for _, from := range []string{"excerpt", "full"} {
		t.Run(from, func(t *testing.T) {
			t.Parallel()
			l := newTalks(t, from)
			one := int64(1)
			l.partner.says = func(n int, _ model.Request) (model.Response, error) {
				return model.Response{Text: map[bool]string{true: "只在高级别说过的话", false: "普通回答"}[n == 1], Model: "partner", RequestID: "synthetic", Usage: &one}, nil
			}
			part := l.about("record", "c00650")
			part.End = 1
			task := l.talk("discussions", l.topic("d1", "怎么看？", part)).Discussion.TaskID
			l.answered(task)
			l.allow("summary", "model_call", "read_summary")
			l.talk("discussions/"+task+"/messages", object{"request_id": "m1", "text": "再说一次"})
			v := l.answered(task)
			sent := l.partner.sent()
			if len(sent) != 2 || len(v.Turns) != 2 || v.Turns[1].Shown.Level != "summary" || len(v.Turns[1].Shown.Omitted) != 1 {
				t.Fatal(string(encoded(v)))
			}
			if all := strings.Join(sent[1].Messages, "\n"); strings.Contains(all, "只在高级别说过的话") || !strings.Contains(all, "回合的回复已省略") || strings.Contains(sent[1].Messages[1], `"excerpt"`) {
				t.Fatal(all)
			}
		})
	}
}
