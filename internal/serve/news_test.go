package serve

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

func pointing(id string, place object) jobs.ToolCall {
	args := encoded(object{"place": place, "question": "这里要不要再看一次？", "reason": "合成理由"})
	return jobs.ToolCall{ID: id, Name: "suggest", Arguments: args}
}

// suggests lets the model make calls in its first turn, and just talk after that.
func (l *talks) suggests(calls ...jobs.ToolCall) {
	one := int64(1)
	l.partner.says = func(n int, _ model.Request) (model.Response, error) {
		r := model.Response{Text: "好的。", Model: "partner", RequestID: "synthetic", Usage: &one}
		if n == 1 {
			r.ToolCalls = calls
		}
		return r, nil
	}
}

func (l *lab) hints(path string) []hintView {
	l.Helper()
	var v struct{ Hints []hintView }
	l.ask(path, nil, &v)
	if v.Hints == nil {
		l.Fatal("no list of hints")
	}
	return v.Hints
}

var coefficient = object{"kind": "coefficient", "id": "x"}

// A hint shows up once, whatever happens to the core and to the window, and moves
// nothing that belongs to the researcher.
func TestHint(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	l.suggests(pointing("one", coefficient), pointing("two", object{"kind": "coefficient", "id": "x", "run": l.other}))
	var before map[string]string
	says := l.partner.says
	l.partner.says = func(n int, q model.Request) (model.Response, error) {
		if n == 1 {
			before = snapshot(t, l.work+"/sessions")
		}
		return says(n, q)
	}
	in := l.topic("d1", "哪里要再看？")
	task := l.talk("discussions", in).Discussion.TaskID
	l.answered(task)
	list := l.hints(siteOf)
	if len(list) != 2 || list[0].Hint == nil || list[1].Hint == nil {
		t.Fatal(string(encoded(list)))
	}
	h := list[0]
	if h.Task != task || h.Place != (agent.Place{Run: l.base, RunSHA256: l.sha, Kind: "coefficient", ID: "x"}) || h.Question != "这里要不要再看一次？" || h.Reason != "合成理由" || h.Seq < 1 || h.At == "" {
		t.Fatal(string(encoded(h)))
	}
	if list[1].Place.Run != l.other || list[1].Seq <= h.Seq {
		t.Fatal(string(encoded(list)))
	}
	if after := snapshot(t, l.work+"/sessions"); !reflect.DeepEqual(before, after) {
		t.Fatal("a hint changed the scene")
	}
	if id, e := l.desk.CallJob(task, 1, "one"); e != nil || id != h.Job {
		t.Fatal(id, e)
	}
	// Another source reports what the call cost.
	must(t, l.desk.s.Settle(h.Job, "elsewhere", 7))
	usage := func() map[string]int64 {
		j, e := l.desk.s.Get(h.Job)
		must(t, e)
		return j.Usage
	}
	booked := usage()
	if len(booked) != 2 || booked["elsewhere"] != 7 {
		t.Fatal(booked)
	}
	zero := int64(0)
	l.ask("session/t01/events?synthetic=true", object{"actor": "researcher", "type": "leave", "request_id": "bye", "events_seq": zero}, nil)
	l.restart()
	l.talk("discussions", in)
	l.talk("discussions/"+task+"/messages", object{"request_id": "m1", "text": "继续"})
	l.answered(task)
	if again := l.hints(siteOf); !reflect.DeepEqual(again, list) || !reflect.DeepEqual(usage(), booked) {
		t.Fatal(string(encoded(again)), usage())
	}
	if other := l.hints("session/t01?synthetic=false"); len(other) != 0 {
		t.Fatal(string(encoded(other)))
	}
	n := 0
	for _, j := range l.look(task).Jobs {
		if j.Tool == "suggest" {
			n++
		}
	}
	if n != 2 {
		t.Fatal(n, "calls")
	}
	// What the call left can no longer be proven.
	must(t, os.WriteFile(l.work+"/tasks/"+task+"/calls/"+h.Job+".json", []byte(`{}`), 0600))
	if bad := l.hints(siteOf); len(bad) != 2 || !bad[0].Damaged || bad[0].Hint != nil || bad[1].Damaged {
		t.Fatal(string(encoded(bad)))
	}
}

// The call ended, and the core before it noted that it cost nothing.
func TestHintUnsettled(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	l.suggests(pointing("one", coefficient))
	var ends atomic.Int32
	hook := func(name string) error {
		if name == "exited" && ends.Add(1) == 2 { // the first is that of the turn
			return errors.New("cut")
		}
		return nil
	}
	l.hook.Store(&hook)
	l.talk("discussions", l.topic("d1", "哪里要再看？"))
	l.until("a hint", func() bool { return len(l.hints(siteOf)) > 0 })
	list := l.hints(siteOf)
	j, e := l.desk.s.Get(list[0].Job)
	must(t, e)
	if len(list) != 1 || j.CostState == "settled" {
		t.Fatal(string(encoded(list)), j.CostState)
	}
	l.restart()
	if again := l.hints(siteOf); !reflect.DeepEqual(again, list) {
		t.Fatal(string(encoded(again)))
	}
}

func TestRefusedHints(t *testing.T) {
	t.Parallel()
	for name, x := range map[string]struct {
		calls   func(*talks) []jobs.ToolCall
		prepare func(*talks)
		outcome string
		reason  string
	}{
		"no grant": {nil, func(l *talks) { l.allow("summary", "model_call", "read_summary") }, "blocked", "denied"},
		"grant for another run": {nil, func(l *talks) {
			sha := runDigest(l.T, l.runs, l.other)
			l.allowBut("summary", func(g *policy.Grant) {
				if g.Action == "propose" {
					g.Object.BaseRunSHA256 = sha
				}
			}, "model_call", "read_summary", "propose")
		}, "blocked", "denied"},
		// The grant is there when the call is planned, and gone in the final review.
		"withdrawn": {nil, func(l *talks) {
			says, check := l.partner.says, l.desk.s.Check
			var ends time.Time
			l.partner.says = func(n int, q model.Request) (model.Response, error) {
				if n == 1 {
					ends = time.Now().Add(time.Second)
					l.allowBut("summary", func(g *policy.Grant) {
						if g.Action == "propose" {
							g.ExpiresAt = ends
						}
					}, "model_call", "read_summary", "propose")
				}
				return says(n, q)
			}
			l.desk.s.Check = func(j *jobs.Job) error {
				if j.Tool == "suggest" {
					time.Sleep(time.Until(ends))
				}
				return check(j)
			}
		}, "blocked", "denied"},
		"run gone meanwhile": {nil, func(l *talks) {
			check := l.desk.s.Check
			l.desk.s.Check = func(j *jobs.Job) error {
				if j.Tool != "suggest" {
					return check(j)
				}
				must(l.T, os.Rename(l.runs+"/"+l.base, l.runs+"/away"))
				defer os.Rename(l.runs+"/away", l.runs+"/"+l.base)
				return check(j)
			}
		}, "blocked", "study"},
		"study of the same name": {func(l *talks) []jobs.ToolCall {
			return []jobs.ToolCall{pointing("one", object{"kind": "coefficient", "id": "x", "run": genuine(l.T, l.runs)})}
		}, nil, "blocked", "study"},
		"no such run": {func(l *talks) []jobs.ToolCall {
			return []jobs.ToolCall{pointing("one", object{"kind": "coefficient", "id": "x", "run": "../" + l.base})}
		}, nil, "blocked", "study"},
		"no such object": {func(l *talks) []jobs.ToolCall {
			return []jobs.ToolCall{pointing("one", object{"kind": "theory_node", "id": "nothing"})}
		}, nil, "blocked", "object"},
		"no question": {func(l *talks) []jobs.ToolCall {
			return []jobs.ToolCall{{ID: "one", Name: "suggest", Arguments: encoded(object{"place": coefficient, "question": " ", "reason": "合成"})}}
		}, nil, "blocked", "schema"},
		"twice": {func(l *talks) []jobs.ToolCall {
			return []jobs.ToolCall{pointing("one", coefficient), pointing("one", coefficient)}
		}, nil, "blocked", "duplicate"},
		"cut": {nil, func(l *talks) { l.at("call-saved", func() error { return errors.New("cut") }) }, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newTalks(t, "summary")
			calls := []jobs.ToolCall{pointing("one", coefficient)}
			if x.calls != nil {
				calls = x.calls(l)
			}
			l.suggests(calls...)
			if x.prepare != nil {
				x.prepare(l)
			}
			task := l.talk("discussions", l.topic("d1", "哪里要再看？")).Discussion.TaskID
			for end := time.Now().Add(patience); ; time.Sleep(20 * time.Millisecond) {
				v := l.look(task)
				if slices.ContainsFunc(v.Jobs, func(j jobView) bool { return j.Tool == "suggest" && (x.outcome == "" || j.Terminal()) }) {
					break
				}
				if s := v.State.State; time.Now().After(end) || s != "running" && s != "idle" {
					t.Fatal("no call: ", string(encoded(v)))
				}
			}
			if x.outcome == "" {
				l.until("the cut", func() bool { return l.look(task).State.State != "running" })
				l.restart()
			}
			if got := l.hints(siteOf); len(got) != 0 {
				t.Fatal(string(encoded(got)))
			}
			if x.outcome == "" {
				// The researcher closes it as done. That says nothing of what it pointed to.
				all := l.look(task).Jobs
				call := all[slices.IndexFunc(all, func(j jobView) bool { return j.Tool == "suggest" })].ID
				l.ask("jobs/"+call+"/resolve", object{"request_id": "closed", "body": object{"outcome": "succeeded", "accept_risk": true, "reason": "已核对"}}, nil)
				if j, e := l.desk.s.Get(call); e != nil || j.Outcome != "succeeded" {
					t.Fatal(string(encoded(j)), e)
				}
				l.ask("session/t01/events?synthetic=true", object{"actor": "researcher", "type": "leave", "request_id": "bye", "events_seq": 0}, nil)
				l.reconnect()
				l.restart()
				if got := l.hints(siteOf); len(got) != 0 || len(l.changes(0).of("hint")) != 0 {
					t.Fatal(string(encoded(got)))
				}
				return
			}
			l.answered(task)
			call := l.talk("discussions/"+task, nil).Discussion.Turns[0].Calls[0]
			if call.Outcome != x.outcome || call.Reason != x.reason || call.Hint != nil {
				t.Fatal(string(encoded(call)))
			}
		})
	}
}

// A model that was not set up to point out anything is not told of the tool, and
// cannot use it.
func TestTaskWithoutHints(t *testing.T) {
	t.Parallel()
	for _, hints := range []bool{false, true} {
		l := newTalks(t, "summary")
		l.suggests(pointing("one", coefficient))
		in := object{"request_id": "t1", "channel": "talk", "study": "t01", "base_run": l.base, "goal": "核对", "by": "tester", "limits": object{"turns": 1}, "fields": l.topic("", "")["fields"], "hints": hints}
		task := l.plainTask(in)
		l.until("the call", func() bool {
			v := l.look(task)
			return len(v.Agent.Turns) > 0 && len(v.Agent.Turns[0].Calls) > 0 && v.Agent.Turns[0].Calls[0].Outcome != ""
		})
		names := []string{}
		for _, x := range l.partner.sent()[0].Tools {
			names = append(names, x.Name)
		}
		if strings.Contains(strings.Join(names, " "), "suggest") != hints || len(l.hints(siteOf)) != map[bool]int{true: 1, false: 0}[hints] {
			t.Fatal(hints, names)
		}
		if c := l.look(task).Agent.Turns[0].Calls[0]; !hints && c.Reason != "tool" {
			t.Fatal(string(encoded(c)))
		}
	}
}

// Two studies of one name each have a discussion with a hint, and neither shows in
// the other. What an old task does not say is not guessed.
func TestTalksOfOneName(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	run := genuine(t, l.runs)
	id := l.pick(run, "base")
	theirs := session.Selection{ID: id, SHA256: digest(string(contents(t, l.work+"/selections/"+id+"/selection.json")))}
	grants := func(p *policy.Policy) {
		p.Channels["talk"] = policy.Channel{Fingerprint: l.fps["talk"], Autonomy: "explore", Egress: "summary"}
		for i, o := range []policy.Object{{BaseRunSHA256: l.sha, Selection: l.selection.ID, SelectionSHA256: l.selection.SHA256}, {BaseRunSHA256: runDigest(t, l.runs, run), Selection: theirs.ID, SelectionSHA256: theirs.SHA256}} {
			o.Study, o.WallSeconds = "t01", 600
			for _, action := range []string{"model_call", "read_summary", "propose"} {
				p.Grants = append(p.Grants, policy.Grant{ID: action + strconv.Itoa(i), Fingerprint: l.fps["talk"], Action: action, Object: o, ExpiresAt: time.Now().Add(time.Hour)})
			}
		}
	}
	l.publish(grants)
	tasks := map[string]string{}
	for kind, in := range map[string]object{"true": l.topic("ours", "哪里要再看？"), "false": l.topic("theirs", "哪里要再看？")} {
		if kind == "false" {
			m := l.about("coefficient", "x")
			m.Run, m.RunSHA256 = run, runDigest(t, l.runs, run)
			in["selection"], in["materials"] = theirs, []agent.Material{m}
		}
		first := len(l.partner.sent()) + 1
		one := int64(1)
		l.partner.says = func(n int, _ model.Request) (model.Response, error) {
			r := model.Response{Text: "好的。", Model: "partner", RequestID: "synthetic", Usage: &one}
			if n == first {
				r.ToolCalls = []jobs.ToolCall{pointing("one", coefficient)}
			}
			return r, nil
		}
		tasks[kind] = l.talk("discussions", in).Discussion.TaskID
		l.answered(tasks[kind])
	}
	type seen struct {
		Changes []happening
		Error   string `json:"changes_error"`
	}
	look := func(kind string) (hints []hintView, x seen, scene sceneView) {
		t.Helper()
		l.ask("session/t01?synthetic="+kind, nil, &scene)
		l.ask("changes?study=t01&after_seq=0&synthetic="+kind, nil, &x)
		return scene.Hints, x, scene
	}
	for kind, task := range tasks {
		var list struct{ Discussions []discussionLine }
		l.ask("discussions?study=t01&synthetic="+kind, nil, &list)
		hints, x, scene := look(kind)
		if len(list.Discussions) != 1 || list.Discussions[0].TaskID != task || len(hints) != 1 || hints[0].Task != task || scene.HintsError != "" || x.Error != "" || len(x.Changes) == 0 || len(scene.Breakpoints) != 1 || scene.Breakpoints[0].BPID != task {
			t.Fatal(kind, string(encoded(list)), string(encoded(scene)), string(encoded(x)))
		}
		for _, y := range x.Changes {
			if y.Task != task {
				t.Fatal(kind, string(encoded(x)))
			}
		}
	}
	// What opened one of them is torn. Its task says whose it was, so only that study is
	// told, and once. Nobody knows whose the other one is, and it might be anybody's.
	opened := l.work + "/discussions/requests/theirs.json"
	good := contents(t, opened)
	must(t, os.WriteFile(opened, []byte("{"), 0600))
	stray := l.work + "/discussions/requests/stray.json"
	must(t, os.WriteFile(stray, []byte("{"), 0600))
	for kind, names := range map[string][]string{"true": {"stray"}, "false": {"stray", tasks["false"]}} {
		var list struct {
			Discussions []discussionLine
			Damaged     []lostTalk
		}
		l.ask("discussions?study=t01&synthetic="+kind, nil, &list)
		var got []string
		for _, x := range list.Damaged {
			got = append(got, x.Name)
		}
		if slices.Sort(got); len(list.Discussions) != len(tasks)-len(names) || !slices.Equal(got, slices.Sorted(slices.Values(names))) {
			t.Error(kind, string(encoded(list)))
		}
	}
	must(t, errors.Join(os.WriteFile(opened, good, 0600), os.Remove(stray)))

	// The journal says which task it was. A file that says something else puts nothing
	// into the wrong study.
	name := "tasks/" + tasks["false"] + "/task.json"
	file := l.work + "/" + name
	whole := contents(t, file)
	// The file is named where the task was registered, and where the file puts it.
	without := func(says, claims string, spoil func()) {
		t.Helper()
		spoil()
		for kind, n := range map[string]int{"true": 1, "false": 0} {
			hints, x, scene := look(kind)
			told := says
			if kind == "true" && claims != kind {
				told = ""
			}
			if len(hints) != n || !strings.Contains(scene.HintsError, told) || !strings.Contains(x.Error, told) || told == "" && x.Error+scene.HintsError != "" || (len(x.Changes) > 0) != (n > 0) || slices.ContainsFunc(x.Changes, func(y happening) bool { return y.Task != tasks["true"] }) {
				t.Error(says, kind, string(encoded(scene)), string(encoded(x)))
			}
		}
		must(t, os.WriteFile(file, whole, 0600))
	}
	for _, y := range []struct {
		claims string
		change func(object)
	}{
		{"true", func(x object) { x["synthetic"] = true }},
		{"", func(x object) { delete(x, "synthetic") }},
		{"", func(x object) { x["study"] = "t02" }},
		{"", func(x object) { x["task_id"] = tasks["true"] }},
	} {
		without(name, y.claims, func() {
			x := unpack[object](t, whole)
			y.change(x)
			must(t, os.WriteFile(file, raw(t, x), 0600))
		})
	}
	without(name, "", func() { must(t, os.Remove(file)) })

	// A task from before its kind was written down is not guessed.
	journal := contents(t, l.work+"/events.jsonl")
	lines := bytes.SplitAfter(journal, []byte("\n"))
	for i, line := range lines {
		if bytes.Contains(line, []byte(`"type":"task"`)) && bytes.Contains(line, []byte(tasks["false"])) {
			lines[i] = bytes.Replace(line, []byte(`"synthetic":false`), []byte(`"synthetic":null`), 1)
		}
	}
	old := bytes.Join(lines, nil)
	if bytes.Equal(old, journal) {
		t.Fatal("the journal is as it was")
	}
	l.shut(l.api)
	must(t, os.WriteFile(l.work+"/events.jsonl", old, 0600))
	l.open()
	l.attach()
	without("没有写明", "true", func() {})
	l.shut(l.api)
	must(t, errors.Join(os.WriteFile(l.work+"/events.jsonl", journal, 0600), os.WriteFile(file, whole, 0600)))
	l.open()
	l.attach()

	// The journal breaks off. What came before it is still sorted by study.
	log, e := os.OpenFile(l.work+"/events.jsonl", os.O_APPEND|os.O_WRONLY, 0600)
	must(t, e)
	_, e = log.WriteString("{\"seq\":\n")
	must(t, errors.Join(e, log.Close()))
	for kind, task := range tasks {
		hints, x, scene := look(kind)
		if len(hints) != 1 || hints[0].Task != task || !strings.Contains(scene.HintsError, "工作日志") || !strings.Contains(x.Error, "工作日志") || len(x.Changes) == 0 {
			t.Fatal(kind, string(encoded(scene)), string(encoded(x)))
		}
		for _, y := range x.Changes {
			if y.Task != task {
				t.Fatal(kind, string(encoded(x)))
			}
		}
	}
}
