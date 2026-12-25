package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http/httptest"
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
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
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
			for _, x := range []policy.Object{{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: l.sha, WallSeconds: 600}, {Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: l.sha, WallSeconds: 600, Selection: l.selection.ID, SelectionSHA256: l.selection.SHA256}} {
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
	return edited(t, runs, func(dir string, m map[string]any) {
		m["synthetic"] = false
		file := dir + "/base.lineage.json"
		must(t, os.WriteFile(file, bytes.Replace(contents(t, file), []byte(`"synthetic": true`), []byte(`"synthetic": false`), 1), 0600))
	})
}

// namesake is the real study that has the id of the synthetic one, with a selection and a
// policy of its own.
type namesake struct {
	*talks
	run, sha  string
	selection session.Selection
}

func (l *talks) namesake() *namesake {
	l.Helper()
	x := &namesake{talks: l, run: genuine(l.T, l.runs)}
	x.sha = runDigest(l.T, l.runs, x.run)
	id := l.pick(x.run, "base")
	x.selection = session.Selection{ID: id, SHA256: digest(string(contents(l.T, l.work+"/selections/"+id+"/selection.json")))}
	x.may("model_call", "read_summary", "propose")
	return x
}

func (x *namesake) topic(id, question string) object {
	m := x.about("coefficient", "x")
	m.Run, m.RunSHA256 = x.run, x.sha
	in := x.talks.topic(id, question, m)
	in["selection"] = x.selection
	return in
}

// may replaces what the channel is allowed in the real study.
func (x *namesake) may(actions ...string) {
	x.Helper()
	p, e := policy.Current(x.desk.s, refs.Study{ID: "t01"})
	must(x.T, e)
	p.Study, p.Synthetic, p.Grants = "t01", jobs.Real, nil
	p.Channels = map[string]policy.Channel{"talk": {Fingerprint: x.fps["talk"], Autonomy: "explore", Egress: "summary"}}
	for _, action := range actions {
		o := policy.Object{Study: "t01", Synthetic: jobs.Real, BaseRunSHA256: x.sha, Selection: x.selection.ID, SelectionSHA256: x.selection.SHA256, WallSeconds: 600}
		p.Grants = append(p.Grants, policy.Grant{ID: action, Fingerprint: x.fps["talk"], Action: action, Object: o, ExpiresAt: time.Now().Add(time.Hour)})
	}
	must(x.T, policy.Publish(x.desk.s, p, true, p.Version))
}

// edited adds a run of the base with other files.
func edited(t *testing.T, runs string, edit func(dir string, manifest map[string]any)) string {
	t.Helper()
	dir := t.TempDir()
	must(t, os.CopyFS(dir, os.DirFS("../../examples/p02-three-maps/t01")))
	manifest := dir + "/base.manifest.json"
	m := unpack[map[string]any](t, contents(t, manifest))
	edit(dir, m)
	sums := m["reference"].(map[string]any)["file_sha256"].(map[string]any)
	for _, f := range m["files"].([]any) {
		f := f.(map[string]any)
		name := f["path"].(string)
		f["sha256"] = digest(string(contents(t, dir+"/"+name)))
		if _, ok := sums[name]; ok {
			sums[name] = f["sha256"]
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
	// It does not depend on what the draft says that it is for.
	for name, target := range map[string]string{"no target": `{}`, "other target": `{"task_id":"agent-none"}`} {
		in := typed(key)
		in["editor"].(map[string]any)["target"] = json.RawMessage(target)
		refuse(name, "session/t01/breakpoints?synthetic=true", in)
		in["bp_id"], in["base_version"] = "bp-new", 0
		refuse(name+", new draft", "session/t01/breakpoints?synthetic=true", in)
	}
	// A draft that goes from one discussion to another has to be fit for both channels.
	const second = `synthetic-"key"-0452`
	must(t, os.WriteFile(l.tools+"/key2", []byte(second+"\n"), 0600))
	l.settings("other", object{"provider": "openai", "endpoint": "http://127.0.0.1:9", "model": policy.Model{Vendor: "synthetic", Name: "partner", Version: "1"}, "max_tokens": 500, "credential": object{"file": l.tools + "/key2"}})
	for id, channel := range map[string]string{"agent-other": "other", "agent-lost": "gone"} {
		must(t, os.MkdirAll(l.work+"/tasks/"+id, 0700))
		must(t, os.WriteFile(l.work+"/tasks/"+id+"/task.json", raw(t, jobs.Task{ID: id, Study: "t01", Synthetic: jobs.Synthetic, Channel: channel}), 0600))
	}
	for name, x := range map[string]struct {
		target, key string
		base        int
	}{
		"channel of the new one":       {"agent-other", second, bp.Version},
		"channel of the old one":       {"agent-other", key, bp.Version},
		"new one, stale":               {"agent-other", second, 0},
		"new one that nobody can tell": {"agent-none", second, bp.Version},
		"new one without its settings": {"agent-lost", second, bp.Version},
		"old one that nobody can tell": {task, second, 7},
		"old one that is not named":    {task, second, 0},
	} {
		in := typed(x.key)
		in["editor"].(map[string]any)["target"], in["base_version"] = object{"task_id": x.target}, x.base
		refuse(name, "session/t01/breakpoints?synthetic=true", in)
	}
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

// rewrite makes a message what it would be if the past had been another one.
func (l *talks) rewrite(name string, edit func(*remark)) {
	l.Helper()
	x := unpack[remark](l.T, contents(l.T, l.work+"/"+name))
	edit(&x)
	x.Digest = x.digest()
	must(l.T, os.WriteFile(l.work+"/"+name, raw(l.T, x), 0600))
}
func (l *talks) rewriteMaterials(task string, version int, edit func(*agent.Materials)) {
	l.Helper()
	name := l.work + "/" + agent.MaterialsFile(task, version)
	x := unpack[agent.Materials](l.T, contents(l.T, name))
	edit(&x)
	must(l.T, os.WriteFile(name, raw(l.T, x), 0600))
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
		Damaged     []lostTalk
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
		x.do()
		l.refused(409, "damaged", "discussions/"+task, nil)
		l.refused(409, "damaged", path, object{"request_id": "m2", "text": "继续"})
		if got := list(); len(got.Discussions) != x.left || x.left == 1 && got.Discussions[0].TaskID != other || len(got.Damaged) == 0 {
			t.Errorf("%s: %+v", name, got)
		} else if strings.HasPrefix(name, "opening ") && (len(got.Damaged) != 1 || got.Damaged[0].Name != task || got.Damaged[0].File != opened) {
			t.Errorf("%s: it is not named once: %+v", name, got.Damaged)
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
	messages := "discussions/" + task + "/messages/"
	for name, at := range map[string]string{messages + "m1.json": "2031-01-02T03:04:05.1Z", messages + "m2.json": "2031-01-02T03:04:05.15Z", opened: "2031-01-02T03:04:05.1Z", "discussions/requests/d2.json": "2031-01-02T03:04:05.15Z"} {
		l.rewrite(name, func(x *remark) { x.At = at })
	}
	l.rewriteMaterials(task, 1, func(x *agent.Materials) { x.At = "2031-01-02T03:04:05.1Z" })
	l.rewriteMaterials(task, 2, func(x *agent.Materials) { x.At = "2031-01-02T03:04:05.1Z" })
	l.rewriteMaterials(other, 1, func(x *agent.Materials) { x.At = "2031-01-02T03:04:05.15Z" })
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
	then := func(x *agent.Kept) {
		x.Content = "当时的合成原文"
		x.SHA256 = digest(x.Content)
		x.ContentSHA256 = x.SHA256
	}
	l.rewrite("discussions/"+task+"/messages/m1.json", func(x *remark) { then(&x.Items[0]) })
	l.rewriteMaterials(task, 2, func(x *agent.Materials) { then(&x.Items[0]) })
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
			then := func(x *agent.Kept) {
				x.Content = "当时的合成原文"
				x.SHA256 = digest(x.Content)
				x.ContentSHA256 = x.SHA256
			}
			l.rewrite("discussions/requests/d1.json", func(x *remark) { then(&x.Items[0]) })
			was := unpack[agent.Materials](l.T, contents(l.T, list[0]))
			then(&was.Items[0])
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

// A reply is repeated only where the ledger lets it, and is said to be left out where
// it does not. The discussion goes on either way.
func TestOtherLevel(t *testing.T) {
	t.Parallel()
	for _, x := range []struct {
		from, to string
		kept     bool
		omitted  int
	}{{"excerpt", "summary", false, 1}, {"full", "summary", false, 1}, {"full", "excerpt", false, 0}, {"excerpt", "full", false, 0}, {"summary", "excerpt", true, 0}, {"summary", "full", true, 0}, {"summary", "summary", true, 1}, {"excerpt", "excerpt", true, 0}, {"full", "full", true, 0}} {
		t.Run(x.from+" to "+x.to, func(t *testing.T) {
			t.Parallel()
			l := newTalks(t, x.from)
			one := int64(1)
			l.partner.says = func(n int, _ model.Request) (model.Response, error) {
				return model.Response{Text: map[bool]string{true: "只在高级别说过的话", false: "普通回答"}[n == 1], Model: "partner", RequestID: "synthetic", Usage: &one}, nil
			}
			part := l.about("record", "c00650")
			part.End = 1
			task := l.talk("discussions", l.topic("d1", "怎么看？", part)).Discussion.TaskID
			l.answered(task)
			l.allow(x.to, "model_call", "read_summary", "read_excerpt")
			for i, id := range []string{"m1", "m2"} { // it goes on after that
				l.talk("discussions/"+task+"/messages", object{"request_id": id, "text": "再说一次"})
				v := l.answered(task)
				sent := l.partner.sent()
				if len(sent) != i+2 || len(v.Turns) != i+2 || v.Turns[i+1].Shown.Level != x.to || len(v.Turns[i+1].Shown.Omitted) != x.omitted {
					t.Fatal(string(encoded(v)))
				}
				if all := strings.Join(sent[i+1].Messages, "\n"); strings.Contains(all, "只在高级别说过的话") != x.kept || strings.Contains(all, "第 1 回合的回复已省略") == x.kept || strings.Contains(all, "第 2 回合的回复已省略") || strings.Contains(sent[i+1].Messages[1], `"excerpt"`) != (x.to == "excerpt") {
					t.Fatal(all)
				}
			}
		})
	}
}

// post sends a request as it was typed.
func (l *lab) post(path, body string) (int, []byte) {
	l.Helper()
	q := httptest.NewRequest("POST", "/v1/"+path, strings.NewReader(body))
	q.Host = host
	q.Header.Set("Authorization", "Bearer "+token)
	q.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	l.ServeHTTP(w, q)
	return w.Code, w.Body.Bytes()
}

// cut has the core fail at a step of a message, and starts another one.
func (l *talks) cut(point, path string, in any) {
	l.Helper()
	l.at(point, func() error { return errors.New("合成中断") })
	if code, got := l.call(path, in); code/100 == 2 {
		l.Fatal(point, string(got))
	}
	l.restart()
}

// The window lost what it sent and has only what the core shows it, which it may
// write down in its own way. That is still the same message.
func TestSendAgainWhatIsShown(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	typed := func(in object) string {
		b, e := json.MarshalIndent(in, " ", "\t")
		must(t, e)
		return strings.ReplaceAll(string(b), "再问", `\u518d问`) + "\n"
	}
	task := ""
	// A filter can be spelled in several ways too.
	filtered := func(branch string) object {
		pos := *l.sends()[0].Pos
		pos.Discussion, pos.Filters = nil, map[string]json.RawMessage{"branch": json.RawMessage(branch), "kept": json.RawMessage(`true`)}
		return object{"request_id": "m2", "text": "看这一支", "pos": pos}
	}
	for _, next := range []func() object{
		func() object { return l.topic("d1", "再问 <1>") },
		func() object { return object{"request_id": "m1", "text": "再问 & 一句"} },
		func() object { return filtered(`["b\u0061se"]`) },
	} {
		body, path := next(), "discussions"
		if task != "" {
			path += "/" + task + "/messages"
		}
		l.at("discussion-requested", func() error { return errors.New("合成中断") })
		if code, got := l.post(path, typed(body)); code/100 == 2 {
			t.Fatal(string(got))
		}
		l.restart()
		var list struct{ Discussions []discussionLine }
		l.ask("discussions?study=t01&synthetic=true", nil, &list)
		task = list.Discussions[0].TaskID
		shown := l.talk("discussions/"+task, nil).Discussion.Messages
		var parsed any // as a window has it
		must(t, json.Unmarshal(shown[len(shown)-1].Request, &parsed))
		var plain bytes.Buffer
		w := json.NewEncoder(&plain)
		w.SetEscapeHTML(false)
		must(t, w.Encode(parsed))
		for _, again := range []string{string(shown[len(shown)-1].Request), plain.String(), typed(body)} {
			if code, got := l.post(path, again); code != 200 {
				t.Fatalf("%d %s\n%s", code, got, again)
			}
		}
		l.answered(task)
	}
	l.refused(409, "conflict", "discussions/"+task+"/messages", filtered(`["other"]`))
	if v := l.talk("discussions/"+task, nil).Discussion; len(v.Messages) != 3 || len(v.Turns) != 3 || len(l.sends()) != 3 || len(l.partner.sent()) != 3 || v.Messages[1].Text != "再问 & 一句" {
		t.Fatal(string(encoded(v)))
	}
}

// A message that replaces the materials arrives several times at once, together with
// another one that has its id.
func TestSameReplacementAtOnce(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	task := l.talk("discussions", l.topic("d1", "这个系数稳不稳？")).Discussion.TaskID
	l.answered(task)
	in := func(text string) object {
		return object{"request_id": "m1", "text": text, "materials": []agent.Material{l.about("record", "c00650")}, "materials_base": 1}
	}
	type answer struct {
		text string
		code int
		body []byte
	}
	answers := make(chan answer, 9)
	// All of them are there before the first is kept.
	must(t, l.desk.s.Locked(func() error {
		for i := range cap(answers) {
			text := []string{"只看这条", "只看这条", "别的话"}[i%3]
			go func() {
				code, got := l.call("discussions/"+task+"/messages", in(text))
				answers <- answer{text, code, got}
			}()
		}
		time.Sleep(time.Second)
		return nil
	}))
	kept := ""
	for range cap(answers) {
		x := <-answers
		if x.code == 200 {
			if kept != "" && kept != x.text {
				t.Fatal("two messages of one id")
			}
			kept = x.text
		} else if !strings.Contains(string(x.body), "已用于另一段内容") {
			t.Fatal(x.code, string(x.body))
		}
	}
	v := l.answered(task)
	if len(v.Messages) != 2 || v.Messages[1].Text != kept || len(v.Materials) != 2 || len(l.sends()) != 2 || len(v.Turns) != 2 {
		t.Fatal(string(encoded(v)))
	}
	for _, text := range []string{"只看这条", "别的话"} {
		if code, _ := l.call("discussions/"+task+"/messages", in(text)); (code == 200) != (text == kept) {
			t.Fatal(text, code)
		}
	}
}

// Nothing is said before what opened the discussion, however far that got.
func TestFirstMessageFirst(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"discussion-task", "discussion-materials", "discussion-breakpoint", "discussion-event"} {
		t.Run(point, func(t *testing.T) {
			t.Parallel()
			l := newTalks(t, "summary")
			in, later := l.topic("d1", "先问这一句"), object{"request_id": "m1", "text": "再问这一句"}
			l.cut(point, "discussions", in)
			var list struct{ Discussions []discussionLine }
			l.ask("discussions?study=t01&synthetic=true", nil, &list)
			task := list.Discussions[0].TaskID
			path := "discussions/" + task + "/messages"
			l.refused(409, "unsent", path, later)
			if v := l.talk("discussions/"+task, nil).Discussion; len(v.Messages) != 1 || len(l.partner.sent()) != 0 {
				t.Fatal(string(encoded(v)))
			}
			l.talk("discussions", in)
			l.answered(task)
			l.talk(path, later)
			l.answered(task)
			sent := l.partner.sent()
			if len(sent) != 2 || !strings.Contains(sent[0].Messages[1], "先问这一句") || strings.Contains(sent[0].Messages[1], "再问这一句") || strings.Index(sent[1].Messages[1], "先问这一句") > strings.Index(sent[1].Messages[1], "再问这一句") {
				t.Fatal(string(encoded(sent)))
			}
		})
	}
}

// Words wait while the model answers. Each keeps the materials that it was said
// about, so those about others are not answered together.
func TestWordsKeepTheirMaterials(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	first, gate := make(chan struct{}), make(chan struct{})
	one := int64(1)
	l.partner.says = func(n int, _ model.Request) (model.Response, error) {
		if n == 1 {
			close(first)
			<-gate
		}
		return model.Response{Text: "好的。", Model: "partner", RequestID: "synthetic", Usage: &one}, nil
	}
	task := l.talk("discussions", l.topic("d1", "甲问")).Discussion.TaskID
	<-first
	path := "discussions/" + task + "/messages"
	l.talk(path, object{"request_id": "m1", "text": "乙问"})
	l.talk(path, object{"request_id": "m2", "text": "丙问", "materials": []agent.Material{l.about("record", "c00650")}, "materials_base": 1})
	l.talk(path, object{"request_id": "m3", "text": "丁问"})
	close(gate)
	v := l.answered(task)
	about := [][]string{{"甲问"}, {"乙问"}, {"丙问", "丁问"}}
	if len(v.Turns) != 3 {
		t.Fatal(string(encoded(v)))
	}
	for i, turn := range v.Turns {
		if len(turn.Inputs) != len(about[i]) || turn.Shown.Materials != []int{1, 1, 2}[i] || len(turn.Shown.Omitted) != []int{0, 0, 1}[i] {
			t.Fatal(i, string(encoded(v.Turns)))
		}
		for _, m := range v.Messages {
			if (m.Turn == turn.JobID) != slices.Contains(about[i], m.Text) || m.Turn == turn.JobID && m.Materials != turn.Shown.Materials {
				t.Fatal(i, string(encoded(m)))
			}
		}
	}
}

// A message that was cut off goes out on the materials that it was about.
func TestLateMessageKeepsItsMaterials(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	theirs := l.about("coefficient", "x")
	theirs.Run, theirs.RunSHA256 = l.other, runDigest(t, l.runs, l.other)
	task := l.talk("discussions", l.topic("d1", "这个系数稳不稳？", theirs)).Discussion.TaskID
	l.answered(task)
	path := "discussions/" + task + "/messages"
	late := object{"request_id": "a", "text": "说的是第一版"}
	l.cut("discussion-requested", path, late)
	calls := len(l.partner.sent())
	must(t, os.Rename(filepath.Join(l.runs, l.other), filepath.Join(l.runs, "away")))
	l.refused(409, "unsent", path, late)
	v := l.talk("discussions/"+task, nil).Discussion
	if m := v.Messages[1]; m.ID != "a" || m.State != "unsent" || !strings.Contains(m.Reason, "材料") || len(l.partner.sent()) != calls {
		t.Fatal(string(encoded(v)))
	}
	must(t, os.Rename(filepath.Join(l.runs, "away"), filepath.Join(l.runs, l.other)))
	l.talk(path, late)
	v = l.answered(task)
	if m, turn := v.Messages[1], v.Turns[len(v.Turns)-1]; m.Materials != 1 || m.Turn != turn.JobID || turn.Shown.Materials != 1 || len(l.partner.sent()) != calls+1 {
		t.Fatal(string(encoded(v)))
	}
}

// A task and a discussion get their names from the ids of the requests. Whoever comes
// second gets nothing of the other.
func TestIdOfAnotherTask(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	plain := func(id string) object {
		return object{"request_id": id, "channel": "talk", "study": "t01", "base_run": l.base, "goal": "核对", "by": "tester", "limits": object{"turns": 1}, "fields": l.topic("", "")["fields"]}
	}
	task := l.plainTask(plain("same"))
	l.until("its answer", func() bool { return len(l.look(task).Agent.Turns) > 0 && l.look(task).Agent.Turns[0].Text != "" })
	for _, in := range []object{l.topic("same", "怎么看？"), l.namesake().topic("same", "怎么看？")} {
		code, got := l.call("discussions", in)
		if x := unpack[talkAnswer](t, got); code != 409 || x.Error.Code != "conflict" || x.Discussion.TaskID != "" || strings.Contains(string(got), "好的。") {
			t.Fatal(code, string(got))
		}
	}
	if _, e := os.Lstat(l.work + "/discussions"); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("something was kept", e)
	}
	// The other way round, and while the discussion is not a task yet.
	l.cut("discussion-requested", "discussions", l.topic("next", "怎么看？"))
	created := plain("next")
	var made struct {
		Copy agent.Copy `json:"visible_copy"`
	}
	l.ask("tasks", created, &made)
	created["copy_sha256"] = made.Copy.SHA256
	l.refused(409, "conflict", "tasks", created)
	mine := l.talk("discussions", l.topic("next", "怎么看？")).Discussion.TaskID
	l.answered(mine)
	// Both at once: one of them has the id, and the other one is told so.
	both := plain("both")
	l.ask("tasks", both, &made)
	both["copy_sha256"] = made.Copy.SHA256
	codes := make(chan int, 2)
	must(t, l.desk.s.Locked(func() error {
		for path, in := range map[string]object{"tasks": both, "discussions": l.topic("both", "怎么看？")} {
			go func() { code, _ := l.call(path, in); codes <- code }()
		}
		time.Sleep(time.Second)
		return nil
	}))
	if a, b := <-codes, <-codes; a+b != 200+409 {
		t.Fatal(a, b)
	}
	var list struct {
		Discussions []discussionLine
		Damaged     []damaged
	}
	l.ask("discussions?study=t01&synthetic=true", nil, &list)
	for _, x := range list.Discussions {
		if talk, e := l.desk.Discusses(x.TaskID); e != nil || !talk {
			t.Fatal(x.TaskID, e)
		}
	}
	if len(list.Damaged) != 0 || len(list.Discussions) < 1 {
		t.Fatalf("%+v", list)
	}
}

// One value in one file is not what it was, and the file is still well formed. That
// is found wherever the file is read, and the model gets nothing of it.
func TestAlteredParts(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "excerpt")
	_, passage := l.quote()
	task := l.talk("discussions", l.topic("d1", "怎么看？", l.about("record", "c00650"), passage)).Discussion.TaskID
	l.answered(task)
	other := l.talk("discussions", l.topic("d2", "另一个问题")).Discussion.TaskID
	l.answered(other)
	path := "discussions/" + task + "/messages"
	late := object{"request_id": "m1", "text": "原来的话"}
	l.cut("discussion-requested", path, late)
	l.cut("discussion-requested", "discussions", l.topic("d3", "还没有送出"))
	opening, said, first := "discussions/requests/d1.json", "discussions/"+task+"/messages/m1.json", agent.MaterialsFile(task, 1)
	item := func(n int) func(object) {
		return func(x object) { x["items"].([]any)[n].(map[string]any)["content"] = "改过的原文" }
	}
	calls, sends := len(l.partner.sent()), len(l.sends())
	type altered struct {
		file, at string
		edit     func(object)
	}
	cases := map[string]altered{
		"words":         {said, task, func(x object) { x["text"] = "改过的话" }},
		"version":       {said, task, func(x object) { x["materials"] = 2 }},
		"channel":       {said, task, func(x object) { x["channel"] = "other" }},
		"question":      {opening, task, func(x object) { x["text"] = "改过的话" }},
		"study":         {opening, task, func(x object) { x["study"].(map[string]any)["synthetic"] = false }},
		"study, unsent": {"discussions/requests/d3.json", "", func(x object) { x["study"].(map[string]any)["synthetic"] = false }},
		"selection":     {opening, task, func(x object) { x["selection"].(map[string]any)["sha256"] = strings.Repeat("0", 64) }},
		"request":       {said, task, func(x object) { x["request"].(map[string]any)["text"] = "改过的话" }},
		"record":        {first, task, item(0)},
		"passage":       {first, task, item(1)},
		"other material": {first, task, func(x object) {
			now := x["items"].([]any)[0].(map[string]any)
			now["content"], now["sha256"], now["content_sha256"] = "改过的原文", digest("改过的原文"), digest("改过的原文")
		}},
		"asked record":    {opening, task, item(0)},
		"asked passage":   {opening, task, item(1)},
		"task's channel":  {"tasks/" + task + "/task.json", task, func(x object) { x["selection"] = "sel-other" }},
		"task's limits":   {"tasks/" + task + "/agent.json", task, func(x object) { x["request_id"] = "d9" }},
		"input's version": {"tasks/" + task + "/agent-inputs.json", task, nil},
	}
	// Whoever wrote it knew the digest of the message, but not what else has to agree.
	for _, name := range []string{"words", "channel", "question", "selection", "asked record", "asked passage"} {
		x := cases[name]
		edit := x.edit
		x.edit = func(now object) {
			edit(now)
			whole := unpack[remark](t, raw(t, now))
			whole.Digest = whole.digest()
			clear(now)
			maps.Copy(now, unpack[object](t, raw(t, whole)))
		}
		cases[name+", with its digest"] = x
	}
	for name, x := range cases {
		file := l.work + "/" + x.file
		was := contents(t, file)
		if x.edit != nil {
			now := unpack[object](t, was)
			x.edit(now)
			must(t, os.WriteFile(file, raw(t, now), 0600))
		} else {
			must(t, os.WriteFile(file, bytes.Replace(was, []byte(`"materials":1`), []byte(`"materials":2`), 1), 0600))
		}
		if bytes.Equal(was, contents(t, file)) {
			t.Fatal(name, "changed nothing")
		}
		named := func(path string, in any) {
			t.Helper()
			code, got := l.call(path, in)
			if y := unpack[struct {
				Error problem
				File  string
			}](t, got); code != 409 || y.Error.Code != "damaged" || y.File != x.file || !strings.Contains(y.Error.Message, x.file) {
				t.Errorf("%s: %s: %d %s", name, path, code, got)
			}
		}
		if x.at != "" {
			named("discussions/"+x.at, nil)
			named(path, late)
			named(path, object{"request_id": "m2", "text": "继续"})
			if x.file == first {
				named("discussions/"+x.at+"/materials?version=1&item=0", nil)
			}
		} else {
			named("discussions", l.topic("d3", "还没有送出"))
		}
		var list struct {
			Discussions []discussionLine
			Damaged     []lostTalk
		}
		l.ask("discussions?study=t01&synthetic=true", nil, &list)
		if !slices.ContainsFunc(list.Discussions, func(x discussionLine) bool { return x.TaskID == other }) || !slices.ContainsFunc(list.Damaged, func(y lostTalk) bool { return y.File == x.file }) {
			t.Errorf("%s: %+v", name, list)
		}
		must(t, os.WriteFile(file, was, 0600))
	}
	if len(l.partner.sent()) != calls || len(l.sends()) != sends {
		t.Fatal("something was sent", len(l.partner.sent())-calls, len(l.sends())-sends)
	}
	l.talk(path, late)
	if v := l.answered(task); v.Messages[1].Text != "原来的话" || v.Messages[1].State != "sent" {
		t.Fatal(string(encoded(v)))
	}
}

// Another file that has the name of the next materials is not taken for them.
func TestOtherMaterialsThere(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	task := l.talk("discussions", l.topic("d1", "这个系数稳不稳？")).Discussion.TaskID
	l.answered(task)
	path := "discussions/" + task + "/messages"
	in := object{"request_id": "m1", "text": "换一份", "materials": []agent.Material{l.about("record", "c00650")}, "materials_base": 1}
	l.cut("discussion-requested", path, in)
	name := agent.MaterialsFile(task, 2)
	x := unpack[agent.Materials](t, contents(t, l.work+"/"+agent.MaterialsFile(task, 1)))
	x.Version = 2
	must(t, os.WriteFile(l.work+"/"+name, raw(t, x), 0600))
	calls := len(l.partner.sent())
	code, got := l.call(path, in)
	if y := unpack[struct{ File string }](t, got); code != 409 || y.File != name || len(l.partner.sent()) != calls {
		t.Fatal(code, string(got))
	}
	// It got there after everything was looked at.
	l.at("discussion-task", func() error {
		first := unpack[remark](t, contents(t, l.work+"/discussions/requests/d2.json"))
		name = agent.MaterialsFile(first.TaskID, 1)
		x.TaskID, x.Version = first.TaskID, 1
		return errors.Join(os.MkdirAll(filepath.Dir(l.work+"/"+name), 0700), os.WriteFile(l.work+"/"+name, raw(t, x), 0600))
	})
	code, got = l.call("discussions", l.topic("d2", "另一个问题", l.about("record", "c00650")))
	if y := unpack[struct{ File string }](t, got); code != 409 || y.File != name || len(l.sends()) != 1 || len(l.partner.sent()) != calls {
		t.Fatal(code, string(got), len(l.sends()))
	}
}

// The job of one discussion is broken. The others do not read it, and it is named
// where it is missed.
func TestBrokenJobOfAnother(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	tasks := []string{}
	for _, id := range []string{"d1", "d2"} {
		task := l.talk("discussions", l.topic(id, "怎么看？")).Discussion.TaskID
		l.answered(task)
		tasks = append(tasks, task)
	}
	job := l.talk("discussions/"+tasks[0], nil).Discussion.Turns[0].JobID
	file := "jobs/" + job + "/job.json"
	whole := contents(t, l.work+"/"+file)
	must(t, os.WriteFile(l.work+"/"+file, whole[:len(whole)/2], 0600))
	code, got := l.call("discussions/"+tasks[0], nil)
	if x := unpack[struct {
		Error problem
		File  string
		Job   string `json:"job_id"`
	}](t, got); code != 409 || x.Error.Code != "damaged" || x.File != file || x.Job != job || !strings.Contains(x.Error.Message, file) {
		t.Fatal(code, string(got))
	}
	if v := l.talk("discussions/"+tasks[1], nil).Discussion; v.State.Waiting != "researcher_input" || len(v.Turns) != 1 {
		t.Fatal(string(encoded(v)))
	}
	var list struct {
		Discussions []discussionLine
		Damaged     []lostTalk
	}
	l.ask("discussions?study=t01&synthetic=true", nil, &list)
	if len(list.Discussions) != 1 || list.Discussions[0].TaskID != tasks[1] || len(list.Damaged) != 1 || list.Damaged[0].Name != tasks[0] || list.Damaged[0].File != file || list.Damaged[0].Job != job {
		t.Fatalf("%+v", list)
	}
	// To go on costs money, and what was spent cannot be added up without that job. The
	// words are kept, the reason names the file, and they go out once it is back.
	path, more, calls := "discussions/"+tasks[1]+"/messages", object{"request_id": "m1", "text": "继续"}, len(l.partner.sent())
	l.talk(path, more)
	l.until("a refusal", func() bool { return l.talk("discussions/"+tasks[1], nil).Discussion.State.State == "blocked" })
	if v := l.talk("discussions/"+tasks[1], nil).Discussion; !strings.Contains(v.State.Detail, file) || v.Messages[1].State != "queued" || len(l.partner.sent()) != calls {
		t.Fatal(string(encoded(v)))
	}
	must(t, os.WriteFile(l.work+"/"+file, whole, 0600))
	l.talk(path, more)
	l.until("the answer", func() bool {
		v := l.talk("discussions/"+tasks[1], nil).Discussion
		return v.Messages[1].State == "sent" && len(l.partner.sent()) == calls+1
	})
	if v := l.answered(tasks[0]); len(v.Turns) != 1 {
		t.Fatal(string(encoded(v)))
	}
}

// The credential is in none of the words of the researcher, but in the passage that
// they quote.
func TestCredentialInAPassage(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "excerpt")
	r, e := lineage.Open(filepath.Join(l.runs, l.base)).Record("c00650")
	must(t, e)
	text := []rune(*r.Text)
	must(t, os.WriteFile(l.tools+"/key", []byte(string(text[:12])+"\n"), 0600))
	l.settings("talk", object{"provider": "openai", "endpoint": "http://127.0.0.1:9", "model": policy.Model{Vendor: "synthetic", Name: "partner", Version: "1"}, "max_tokens": 500, "credential": object{"file": l.tools + "/key"}})
	l.fps["talk"] = l.probe("talk")
	must(t, agent.PassTrial(l.desk.s, "talk", l.fps["talk"], "synthetic", "合成樣例"))
	l.allow("excerpt", "model_call", "read_summary", "read_excerpt")
	refuse := func(path string, in object) {
		t.Helper()
		before := snapshot(t, l.work)
		if code, got := l.call(path, in); code != 403 || !strings.Contains(string(got), "凭据") || strings.Contains(string(got), string(text)) {
			t.Fatal(code, string(got))
		}
		if !reflect.DeepEqual(snapshot(t, l.work), before) {
			t.Fatal("something was left in the workspace")
		}
	}
	refuse("discussions", l.topic("bad", "怎么看这条？", l.about("record", "c00650")))
	task := l.talk("discussions", l.topic("d1", "这个系数稳不稳？")).Discussion.TaskID
	l.answered(task)
	refuse("discussions/"+task+"/messages", object{"request_id": "m1", "text": "看这条", "materials": []agent.Material{l.about("record", "c00650")}, "materials_base": 1})
}
