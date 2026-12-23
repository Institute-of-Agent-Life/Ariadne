package serve

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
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
	l.desk.s.Settle(h.Job, "elsewhere", 7)
	zero := int64(0)
	l.ask("session/t01/events?synthetic=true", object{"actor": "researcher", "type": "leave", "request_id": "bye", "events_seq": zero}, nil)
	l.restart()
	l.talk("discussions", in)
	l.talk("discussions/"+task+"/messages", object{"request_id": "m1", "text": "继续"})
	l.answered(task)
	if again := l.hints(siteOf); !reflect.DeepEqual(again, list) {
		t.Fatal(string(encoded(again)))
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
		var made struct {
			Copy agent.Copy `json:"visible_copy"`
			Task string     `json:"task_id"`
		}
		l.ask("tasks", in, &made)
		in["copy_sha256"] = made.Copy.SHA256
		l.ask("tasks", in, &made)
		l.until("the call", func() bool {
			v := l.look(made.Task)
			return len(v.Agent.Turns) > 0 && len(v.Agent.Turns[0].Calls) > 0 && v.Agent.Turns[0].Calls[0].Outcome != ""
		})
		names := []string{}
		for _, x := range l.partner.sent()[0].Tools {
			names = append(names, x.Name)
		}
		if strings.Contains(strings.Join(names, " "), "suggest") != hints || len(l.hints(siteOf)) != map[bool]int{true: 1, false: 0}[hints] {
			t.Fatal(hints, names)
		}
		if c := l.look(made.Task).Agent.Turns[0].Calls[0]; !hints && c.Reason != "tool" {
			t.Fatal(string(encoded(c)))
		}
	}
}
