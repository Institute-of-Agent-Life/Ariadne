package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	decided "github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// away moves something out of its place, and back. Who looks for a library that is
// gone makes an empty one.
func away(t *testing.T, name string) (back func()) {
	t.Helper()
	must(t, os.Rename(name, name+"-away"))
	return func() { t.Helper(); must(t, errors.Join(os.RemoveAll(name), os.Rename(name+"-away", name))) }
}

// rests waits until nobody advances a task.
func (l *talks) rests(task string) {
	l.Helper()
	l.until("rest", func() bool { return l.desk.engine.state(task).State != "running" })
}

// foreign is a record of the other run, which a channel at the lowest level does not see.
func (l *talks) foreign() agent.Material {
	m := l.about("record", "c00650")
	m.Run, m.RunSHA256 = l.other, runDigest(l.T, l.runs, l.other)
	return m
}

// A message that was answered is on record. To send it again changes nothing and needs
// no permission, and moves nothing else in the discussion.
func TestAnsweredAgain(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	opening, first := l.topic("d1", "怎么看？"), object{"request_id": "m1", "text": "再问"}
	task := l.talk("discussions", opening).Discussion.TaskID
	l.answered(task)
	path := "discussions/" + task + "/messages"
	l.talk(path, first)
	l.answered(task)
	calls, sends := len(l.partner.sent()), l.sends()
	again := func(last string) {
		t.Helper()
		for path, in := range map[string]object{"discussions": opening, path: first} {
			v := l.talk(path, in).Discussion
			if m := v.Messages; m[0].State != "sent" || m[1].State != "sent" || m[len(m)-1].State != last {
				t.Fatal(string(encoded(m)))
			}
		}
		time.Sleep(300 * time.Millisecond)
		if l.rests(task); len(l.partner.sent()) != calls || !reflect.DeepEqual(l.sends(), sends) {
			t.Fatal("something went on", len(l.partner.sent())-calls)
		}
	}
	l.allow("none", "model_call", "read_summary")
	again("sent")
	l.allow("summary", "model_call", "read_summary")
	second := object{"request_id": "m2", "text": "还没有回答的"}
	l.cut("discussion-input", path, second)
	sends = l.sends()
	again("queued")
	changed := object{"request_id": "m1", "text": "再问", "materials": []agent.Material{l.about("record", "c00650")}, "materials_base": 1}
	l.refused(409, "conflict", path, changed)
	l.talk(path, second)
	if v := l.answered(task); v.Messages[2].State != "sent" || len(l.partner.sent()) != calls+1 {
		t.Fatal(string(encoded(v)))
	}
}

// What a turn is about is looked at once more before it leaves, also what the model
// does not see. The words wait until that is as it was, and nothing overtakes them.
func TestMaterialsBeforeSending(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"run", "library"} {
		for _, stage := range []string{"launch", "price"} {
			t.Run(source+" "+stage, func(t *testing.T) {
				t.Parallel()
				l := newTalks(t, "summary")
				hidden, lies := l.foreign(), filepath.Join(l.runs, l.other)
				if source == "library" {
					_, hidden = l.quote()
					lies = l.work + "/library"
				}
				var back func()
				gone := make(chan struct{})
				lose := func() error { back = away(t, lies); close(gone); return nil }
				if stage == "launch" {
					l.at("turn-launch", lose)
				} else {
					l.prices(map[string]int64{"helper/assist_code": 5})
				}
				opening := l.topic("d1", "先问的话", l.about("coefficient", "x"), hidden)
				task := l.talk("discussions", opening).Discussion.TaskID
				if stage == "price" {
					l.until("a question about the price", func() bool { return l.look(task).State.Waiting == "budget_confirm" })
					must(t, lose())
					l.ask("budget/confirm", object{"request_id": "yes", "body": object{"job_id": l.look(task).State.Job, "amount": 1, "confirm": confirmCost}}, nil)
				}
				<-gone
				l.until("an end", func() bool { return l.look(task).State.State == "blocked" || len(l.partner.sent()) > 0 })
				l.rests(task)
				v := l.talk("discussions/"+task, nil).Discussion
				if len(l.partner.sent()) != 0 || v.State.State != "blocked" || !strings.Contains(v.State.Detail, "材料") || v.Messages[0].State != "queued" {
					t.Fatal(len(l.partner.sent()), string(encoded(v)))
				}
				if stage == "price" && v.Turns[0].Waiting != "budget_confirm" {
					t.Fatal("the turn does not wait any more", string(encoded(v.Turns)))
				}
				path, later := "discussions/"+task+"/messages", object{"request_id": "m1", "text": "后问的话"}
				l.refused(409, "unsent", path, later)
				if len(l.partner.sent()) != 0 {
					t.Fatal("the later words overtook the first ones")
				}
				back()
				l.talk("discussions", opening)
				l.until("the first answer", func() bool { return len(l.partner.sent()) == 1 })
				l.answered(task)
				l.prices(map[string]int64{"talk/model_call": 1})
				l.talk(path, later)
				v = l.answered(task)
				sent := l.partner.sent()
				if len(sent) != 2 || !strings.Contains(sent[0].Messages[1], "先问的话") || strings.Contains(sent[0].Messages[1], "后问的话") || !strings.Contains(sent[1].Messages[1], "后问的话") || v.Messages[1].State != "sent" {
					t.Fatal(string(encoded(sent)), string(encoded(v)))
				}
			})
		}
	}
}

// A message that was kept and did not get to the model is the next one that it gets. A
// later one cannot overtake it with other materials.
func TestEarlierMessageFirst(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"discussion-requested", "discussion-materials", "discussion-event"} {
		t.Run(point, func(t *testing.T) {
			t.Parallel()
			l := newTalks(t, "summary")
			task := l.talk("discussions", l.topic("d1", "怎么看？")).Discussion.TaskID
			l.answered(task)
			path := "discussions/" + task + "/messages"
			first := object{"request_id": "m1", "text": "先说的话", "materials": []agent.Material{l.foreign()}, "materials_base": 1}
			later := object{"request_id": "m2", "text": "后说的话", "materials": []agent.Material{l.about("record", "c00650")}, "materials_base": 2}
			l.cut(point, path, first)
			sends := l.sends()
			back := away(t, filepath.Join(l.runs, l.other))
			l.refused(409, "unsent", path, first)
			for _, in := range []object{later, {"request_id": "m3", "text": "再后的话"}} {
				code, got := l.call(path, in)
				if x := unpack[talkAnswer](t, got); code != 409 || x.Error.Code != "unsent" || x.MessageID != "m1" || !strings.Contains(x.Error.Message, "先说的话") {
					t.Error(code, string(got))
				}
			}
			time.Sleep(200 * time.Millisecond)
			l.rests(task)
			if v := l.talk("discussions/"+task, nil).Discussion; len(l.partner.sent()) != 1 || len(v.Messages) != 2 {
				t.Fatal(len(l.partner.sent()), string(encoded(v)))
			}
			back()
			l.talk(path, first)
			l.answered(task)
			l.talk(path, later)
			v := l.answered(task)
			sent := l.partner.sent()
			if len(sent) != 3 || !strings.Contains(sent[1].Messages[1], "先说的话") || strings.Contains(sent[1].Messages[1], "后说的话") || !strings.Contains(sent[2].Messages[1], "后说的话") || v.Messages[1].ID != "m1" || v.Messages[2].ID != "m2" {
				t.Fatal(string(encoded(sent)), string(encoded(v)))
			}
			if now := l.sends(); len(now) != 3 || !reflect.DeepEqual(now[:len(sends)], sends) {
				t.Fatal(string(encoded(now)))
			}
		})
	}
}

// One that is on its way is not taken for one that was left behind.
func TestMessageOnItsWay(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"discussion-requested", "discussion-event"} {
		t.Run(point, func(t *testing.T) {
			t.Parallel()
			l := newTalks(t, "summary")
			task := l.talk("discussions", l.topic("d1", "怎么看？")).Discussion.TaskID
			l.answered(task)
			path, second := "discussions/"+task+"/messages", make(chan string, 1)
			l.at(point, func() error {
				go func() {
					code, got := l.call(path, object{"request_id": "m2", "text": "紧接着说的话"})
					second <- strings.Repeat(string(got), min(code/201, 1))
				}()
				select {
				case bad := <-second:
					t.Error("it did not wait ", bad)
					second <- ""
				case <-time.After(300 * time.Millisecond):
				}
				return nil
			})
			l.talk(path, object{"request_id": "m1", "text": "先说的话"})
			if bad := <-second; bad != "" {
				t.Fatal(bad)
			}
			if v := l.answered(task); len(v.Messages) != 3 || v.Messages[1].ID != "m1" || v.Messages[2].State != "sent" {
				t.Fatal(string(encoded(v)))
			}
		})
	}
}

// watched has a peer look at every turn before the researcher lets it go.
func (l *talks) watched() {
	l.Helper()
	script := l.tools + "/peer.json"
	must(l.T, os.WriteFile(script, raw(l.T, object{"turns": []any{object{"expect": object{"tools": []string{}, "contains": "model_call"},
		"response": object{"text": "agree\n範圍只有這段討論。", "tool_calls": []any{}, "usage": object{"input_tokens": 1, "output_tokens": 1}, "request_id": "synthetic-peer"}}}}), 0600))
	l.settings("peer", object{"provider": "fake", "model": policy.Model{Vendor: "another", Name: "reviewer", Version: "1"}, "script": script})
	open := l.desk.Provider
	l.desk.Provider = func(s model.Settings) (model.Provider, error) {
		p, e := open(s)
		if x, ok := p.(partnerLine); ok && s.ID == "peer" {
			p = x.Provider
		}
		return p, e
	}
	l.fps["peer"] = l.probe("peer")
	must(l.T, agent.PassTrial(l.desk.s, "peer", l.fps["peer"], "synthetic", "合成樣例"))
	l.prices(map[string]int64{"talk/model_call": 1, "peer/model_call": 1})
	l.publish(func(p *policy.Policy) {
		p.Risks = []string{"model_call"}
		grant := func(id, channel, action string, o policy.Object) {
			o.Study, o.Synthetic, o.BaseRunSHA256, o.WallSeconds = "t01", jobs.Synthetic, l.sha, 600
			p.Grants = append(p.Grants, policy.Grant{ID: id, Fingerprint: l.fps[channel], Action: action, Object: o, ExpiresAt: time.Now().Add(time.Hour)})
		}
		p.Channels["talk"] = policy.Channel{Fingerprint: l.fps["talk"], Autonomy: "explore", Egress: "summary"}
		both := func(channel, action string) {
			grant(channel+"-"+action, channel, action, policy.Object{})
			grant(channel+"-"+action+"-chosen", channel, action, policy.Object{Selection: l.selection.ID, SelectionSHA256: l.selection.SHA256})
		}
		for _, action := range []string{"model_call", "read_summary", "propose", "resume_after_risk"} {
			both("talk", action)
		}
		p.Channels["peer"] = policy.Channel{Fingerprint: l.fps["peer"], Autonomy: "trial", Egress: "summary"}
		both("peer", "model_call")
		both("peer", "resume_after_risk")
	})
}

// A turn that waits for the researcher's word goes on waiting if its materials are not
// there, as one that waits for a price does. They let it go when these are back, or stop
// it. Then the message gets another turn, which is reviewed like the first.
func TestMaterialsBeforeApproval(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"back", "stopped"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			l := newTalks(t, "summary")
			l.watched()
			opening := l.topic("d1", "先问的话", l.about("coefficient", "x"), l.foreign())
			task := l.talk("discussions", opening).Discussion.TaskID
			n := 0
			step := func(job, way string, body object) (int, []byte) {
				n++
				return l.settled("jobs/"+job+"/"+way, object{"request_id": way + strconv.Itoa(n), "body": body})
			}
			paused := func(not string) (job string) {
				t.Helper()
				l.until("a turn that waits", func() bool {
					now := l.look(task).State
					job = now.Job
					return now.Waiting == "paused" && job != not
				})
				return job
			}
			yes := object{"confirm": confirmRisk, "reason": "已核對"}
			review := func(job string) {
				t.Helper()
				if code, got := step(job, "resume", yes); code/100 == 2 || len(l.partner.sent()) != 0 {
					t.Fatal("not reviewed", code, string(got))
				}
				if code, got := step(job, "review", object{"channel": "peer"}); code != 200 {
					t.Fatal(code, string(got))
				}
				// The review is a turn of a model too, and waits for a word of its own.
				risk, e := policy.RiskState(l.desk.s, job)
				must(t, e)
				if code, got := step(jobs.ID(risk.Review.RequestID), "resume", yes); code != 200 {
					t.Fatal(code, string(got), string(encoded(risk)))
				}
			}
			job := paused("")
			review(job)
			back := away(t, filepath.Join(l.runs, l.other))
			if code, got := step(job, "resume", yes); code != 409 || !strings.Contains(string(got), "材料") || len(l.partner.sent()) != 0 {
				t.Fatal(code, string(got))
			}
			if x := l.look(task).State; x.Waiting != "paused" || x.Job != job {
				t.Fatal(string(encoded(x)))
			}
			if how == "stopped" {
				if code, got := step(job, "stop", object{}); code != 200 {
					t.Fatal(code, string(got))
				}
				back()
				l.talk("discussions", opening)
				job = paused(job)
				review(job)
			} else {
				back()
			}
			if code, got := step(job, "resume", yes); code != 200 {
				risk, _ := policy.RiskState(l.desk.s, job)
				t.Fatal(code, string(got), string(encoded(risk)))
			}
			v := l.answered(task)
			if m := v.Messages[0]; m.State != "sent" || m.Turn != job || len(l.partner.sent()) != 1 || len(l.sends()) != 1 {
				t.Fatal(string(encoded(v)))
			}
		})
	}
}

// What the synthetic study allows does not serve a discussion of the real one with its
// id, nor the other way round. A result that is quoted in one was not seen in the other.
func TestDiscussionsOfTwins(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	theirs := l.namesake()
	theirs.may()
	quote := "系数约为 " + l.estimate()
	opening := theirs.topic("theirs", quote)
	denied := func(in object) {
		t.Helper()
		sent := len(l.partner.sent())
		if code, got := l.call("discussions", in); code != 409 || !strings.Contains(string(got), `"cause":"unauthorized"`) || len(l.partner.sent()) != sent {
			t.Fatal(code, string(got))
		}
	}
	seen := func(study refs.Study) (out []string) {
		t.Helper()
		log, e := l.desk.site(record.Study(study)).Events()
		must(t, e)
		for _, x := range log {
			if x.Type == session.ResultShown && x.Surface == "task" {
				out = append(out, x.Shown.Run)
			}
		}
		return out
	}
	practice, real := refs.Study{ID: "t01", Synthetic: true}, refs.Study{ID: "t01"}
	before := seen(practice)
	denied(opening)
	theirs.may("model_call", "read_summary")
	l.publish(nil)
	task := l.talk("discussions", opening).Discussion.TaskID
	l.answered(task)
	if got := seen(real); !slices.Contains(got, theirs.run) || slices.Contains(got, l.base) || !slices.Equal(seen(practice), before) {
		t.Fatal(got, before, seen(practice))
	}
	denied(l.topic("ours", "怎么看？"))
	for path, in := range map[string]any{"tasks/" + task + "?synthetic=true": nil, "discussions/" + task + "?study=t01&synthetic=true": nil, "discussions/" + task + "/messages?synthetic=true": object{"request_id": "m1", "text": "再问"}} {
		l.refused(400, "bad_request", path, in)
	}
	// Whose task it is, the run that it began from still tells.
	file := l.work + "/tasks/" + task + "/task.json"
	whole := contents(t, file)
	must(t, os.WriteFile(file, bytes.Replace(whole, []byte(`"synthetic":false,`), nil, 1), 0600))
	l.desk.bench.Shown = OpenShownLog(l.runs, l.work)
	l.ask("tasks/"+task, nil, nil)
	if bytes.Equal(contents(t, file), whole) || !slices.Equal(seen(practice), before) {
		t.Fatal(before, seen(practice))
	}
	l.refused(400, "bad_request", "tasks/"+task+"?synthetic=true", nil)
	log, e := l.desk.site(record.Study(real)).Events()
	must(t, e)
	i := slices.IndexFunc(log, func(x session.Event) bool { return x.Type == "discuss_send" })
	read := session.Event{Actor: "researcher", Type: "discuss_read", RequestID: "v1", Pos: log[i].Pos}
	l.refused(409, "other_study", "session/t01/events?synthetic=true", read)
	l.ask("session/t01/events?synthetic=false", read, nil)
	must(t, os.WriteFile(file, whole, 0600))

	// Whether an unsent message may go now is a question to the policy of the same study.
	l.cut("discussion-requested", "discussions/"+task+"/messages", object{"request_id": "m1", "text": "再问"})
	why := func() string {
		t.Helper()
		m := l.talk("discussions/"+task, nil).Discussion.Messages[1]
		if m.State != "unsent" {
			t.Fatal(string(encoded(m)))
		}
		return m.Reason
	}
	if got := why(); got != "上次没有送完，可以再送一次" {
		t.Error(got)
	}
	theirs.may("read_summary")
	l.allow("summary", "model_call", "read_summary")
	if got := why(); got == "上次没有送完，可以再送一次" {
		t.Error("told by the policy of the synthetic study")
	}
}

// The version of the materials that a turn was composed from is pinned in it. Another
// one is not taken for it, even if everything else agrees with that.
func TestVersionBeforeSending(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	in, done := l.topic("d1", "怎么看？"), make(chan struct{})
	l.at("turn-launch", func() error {
		defer close(done)
		tasks, e := os.ReadDir(l.work + "/tasks")
		for _, x := range tasks {
			if _, e := os.Stat(l.work + "/" + agent.MaterialsFile(x.Name(), 1)); e == nil {
				const at = "2031-01-02T03:04:05Z"
				l.rewrite("discussions/requests/d1.json", func(x *remark) { x.At = at })
				l.rewriteMaterials(x.Name(), 1, func(x *agent.Materials) { x.At = at })
			}
		}
		return e
	})
	task := l.talk("discussions", in).Discussion.TaskID
	<-done
	l.until("an end", func() bool { return l.look(task).State.State == "blocked" || len(l.partner.sent()) > 0 })
	if v := l.talk("discussions/"+task, nil).Discussion; len(l.partner.sent()) != 0 || v.Messages[0].State != "queued" || v.Turns[0].Shown == nil || v.Turns[0].Shown.Materials != 1 {
		t.Fatal(string(encoded(v)))
	}
	l.talk("discussions", in)
	if v := l.answered(task); len(l.partner.sent()) != 1 || v.Messages[0].State != "sent" {
		t.Fatal(string(encoded(v)))
	}
}

// Of the files that tell of each other one is gone or says something else. It is named,
// nothing more is sent in that discussion, and the other one goes on.
func TestPartsThatMissEachOther(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	task := l.talk("discussions", l.topic("d1", "怎么看？")).Discussion.TaskID
	job := l.answered(task).Turns[0].JobID
	other := l.talk("discussions", l.topic("d2", "另一个问题")).Discussion.TaskID
	l.answered(other)
	path := "discussions/" + task + "/messages"
	second := object{"request_id": "m1", "text": "换一份", "materials": []agent.Material{l.about("record", "c00650")}, "materials_base": 1}
	third := object{"request_id": "m2", "text": "怎么看？"} // the words of the first message
	list := "tasks/" + task + "/agent-inputs.json"
	inputs := func() []agent.Input { return unpack[[]agent.Input](t, contents(t, l.work+"/"+list)) }
	remove := func(name string) func() { return func() { must(t, os.Remove(l.work+"/"+name)) } }
	spoil := func(name, file, job string, do func()) {
		t.Helper()
		was, calls := contents(t, l.work+"/"+file), len(l.partner.sent())
		do()
		defer func() { must(t, os.WriteFile(l.work+"/"+file, was, 0600)) }()
		for path, in := range map[string]any{"discussions/" + task: nil, path: third, path + "?": object{"request_id": "m9", "text": "继续"}} {
			code, got := l.call(path, in)
			if x := unpack[struct {
				Error problem
				File  string
				Job   string `json:"job_id"`
			}](t, got); code != 409 || x.Error.Code != "damaged" || x.File != file || x.Job != job {
				t.Errorf("%s: %s: %d %s", name, path, code, got)
			}
		}
		// Nor does it go on when the task is told to.
		l.call("tasks/"+task+"/resume", object{"request_id": "go-" + digest(name)[:8], "body": object{}})
		time.Sleep(200 * time.Millisecond)
		if l.rests(task); len(l.partner.sent()) != calls {
			t.Errorf("%s: something was sent", name)
		}
		var all struct {
			Discussions []discussionLine
			Damaged     []lostTalk
		}
		l.ask("discussions?study=t01&synthetic=true", nil, &all)
		if len(all.Discussions) != 1 || all.Discussions[0].TaskID != other || len(all.Damaged) != 1 || all.Damaged[0].File != file {
			t.Errorf("%s: %+v", name, all)
		}
	}
	l.talk(path, second)
	l.answered(task)
	l.cut("discussion-input", path, third)
	words := "tasks/" + task + "/inputs/" + inputs()[2].ID + ".json"
	spoil("a name twice", list, "", func() {
		all := inputs()
		all[2].ID = all[0].ID
		must(t, os.WriteFile(l.work+"/"+list, raw(t, all), 0600))
	})
	spoil("digest of other words", list, "", func() {
		all := inputs()
		all[2].SHA256 = all[1].SHA256
		must(t, os.WriteFile(l.work+"/"+list, raw(t, all), 0600))
	})
	spoil("words of nobody", list, "", func() {
		all := inputs()
		all[0].RequestID = ""
		must(t, os.WriteFile(l.work+"/"+list, raw(t, all), 0600))
	})
	// The turn of the first message left, and then does not say what it answered.
	turn := "jobs/" + job + "/job.json"
	for _, change := range []func(object){func(args object) { delete(args, "inputs") }, func(args object) { args["inputs"] = nil }} {
		spoil("answered what", turn, job, func() { must(t, edit(func(x object) { change(x["args"].(object)) })(l.work+"/"+turn)) })
	}
	spoil("words lost", words, "", remove(words))
	spoil("other words", words, "", func() {
		must(t, os.WriteFile(l.work+"/"+words, bytes.Replace(contents(t, l.work+"/"+words), []byte("怎么看？"), []byte("改过的话"), 1), 0600))
	})
	message := path + "/m2.json"
	spoil("another message", message, "", func() {
		l.rewrite(message, func(x *remark) {
			in := messageRequest{RequestID: "m2", Text: "改过的话"}
			x.Text, x.Request, x.SHA256 = in.Text, raw(t, in), versionfs.Meaning(in)
			third = unpack[object](t, x.Request)
		})
	})
	third = object{"request_id": "m2", "text": "怎么看？"}
	spoil("job lost", "jobs/"+job+"/job.json", job, remove("jobs/"+job+"/job.json"))
	remove("jobs/" + job + "/job.json")()
	calls := len(l.partner.sent())
	l.talk("discussions/"+other+"/messages", object{"request_id": "o1", "text": "这段照常"})
	l.answered(other)
	if len(l.partner.sent()) != calls+1 {
		t.Fatal("the other discussion was held up")
	}
	l.restart() // the journal still has it
	l.talk(path, third)
	if v := l.answered(task); len(v.Turns) != 3 || v.Messages[2].State != "sent" || len(l.partner.sent()) != calls+2 {
		t.Fatal(string(encoded(v)))
	}
	// A message that was cut off before it was handed over is missed by its materials.
	fourth := object{"request_id": "m3", "text": "又换一份", "materials": []agent.Material{l.about("coefficient", "x")}, "materials_base": 2}
	l.cut("discussion-materials", path, fourth)
	third = fourth
	for _, id := range []string{"m3", "m1"} {
		said := "discussions/" + task + "/messages/" + id + ".json"
		spoil("materials without "+id, said, "", remove(said))
	}
	l.talk(path, fourth)
	if v := l.answered(task); v.Messages[3].State != "sent" || len(v.Materials) != 3 {
		t.Fatal(string(encoded(v)))
	}
}

// A turn that is being registered is not one that was lost.
func TestRegistrationCutOff(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"step-synced", "request-synced", "before-registered", "registered-synced", "registered"} {
		t.Run(point, func(t *testing.T) {
			t.Parallel()
			l := newTalks(t, "summary")
			l.at(point, func() error { return errors.New("合成中断") })
			in := l.topic("d1", "怎么看？")
			task := l.talk("discussions", in).Discussion.TaskID
			l.rests(task)
			look := func() {
				t.Helper()
				var list struct {
					Discussions []discussionLine
					Damaged     []lostTalk
				}
				l.ask("discussions?study=t01&synthetic=true", nil, &list)
				if v := l.talk("discussions/"+task, nil).Discussion; len(list.Discussions) != 1 || len(list.Damaged) != 0 || v.Messages[0].State != "queued" || len(l.partner.sent()) != 0 {
					t.Fatal(string(encoded(list)), string(encoded(v)))
				}
			}
			look()
			l.restart()
			look()
			l.talk("discussions", in)
			if v := l.answered(task); v.Messages[0].State != "sent" || len(l.partner.sent()) != 1 {
				t.Fatal(string(encoded(v)))
			}
		})
	}
}

// The records about an object are those of its own study, whatever the address says.
func TestHistoryOfAnotherStudy(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	p := l.proposal("p1")
	quote := l.estimate()
	no := choose("h1", "reject", holdOn(p, "proposal", p.ID))
	no["reason"] = "系数约为 " + quote
	made := l.decide(no)
	var now struct{ Current *decided.Mainline }
	l.ask(line, nil, &now)
	other := choose("m1", "mainline", mainlineOf(l.other, now.Current.Version))
	other["reason"] = no["reason"]
	chosen := l.decide(other)
	// A later one rests on a run of the real study that has this id.
	l.ask(line, nil, &now)
	cites := choose("m2", "mainline", mainlineOf(l.base, now.Current.Version))
	cites["evidence"] = []object{{"kind": "run", "id": genuine(t, l.runs)}}
	l.decide(cites)
	broken := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(broken, "sessions", refs.Study{ID: "t01", Synthetic: true}.Dir(), "activity.jsonl"), 0700))
	for _, object := range []string{"proposal:" + p.ID, "decision:" + made.ID, "run:" + l.base} {
		at := "history?object=" + object
		l.desk.bench.Shown = OpenShownLog(l.runs, l.work)
		for _, x := range []string{"&study=t02", "&study=t02&synthetic=true", "&study=t01&synthetic=false"} {
			if code, got := l.call(at+x, nil); code != 400 || strings.Contains(string(got), quote) {
				t.Errorf("%s: %d %s", at+x, code, got)
			}
		}
		l.ask(at+"&study=t01&synthetic=true", nil, nil)
		l.desk.bench.Shown = OpenShownLog(l.runs, broken)
		if strings.HasPrefix(object, "run:") {
			continue // nobody said anything about it
		}
		for _, x := range []string{"", "&study=t01"} {
			if code, got := l.call(at+x, nil); code != 503 || strings.Contains(string(got), quote) {
				t.Errorf("%s: %d %s", at+x, code, got)
			}
		}
	}
	// What cannot be told about a run does not undo what is known about the rest.
	l.desk.bench.Shown = OpenShownLog(l.runs, l.work)
	kept := func() int {
		log, e := l.desk.site(record.Study{ID: "t01", Synthetic: true}).Events()
		must(t, e)
		return len(log)
	}
	away(t, filepath.Join(l.runs, l.other, "manifest.json"))
	for _, object := range []string{"decision:" + chosen.ID, mainlineObject} {
		at, was := "history?object="+object, kept()
		for _, x := range []string{"&study=t02", "&study=t02&synthetic=true", "&study=t01&synthetic=false"} {
			if code, got := l.call(at+x, nil); code != 400 || strings.Contains(string(got), quote) || kept() != was {
				t.Errorf("%s: %d %s", at+x, code, got)
			}
		}
		if code, got := l.call(at+"&study=t01&synthetic=true", nil); code != 200 || !strings.Contains(string(got), quote) {
			t.Errorf("%s: %d %s", at, code, got)
		}
	}
}

// Without the receipt of the complete copy nobody can say what an old reply was made
// from. It is not repeated, and the receipt is named.
func TestLostCopyReceipt(t *testing.T) {
	t.Parallel()
	// The ledger itself finds a receipt that differs from its request.
	lower := func(name string) error {
		change := edit(func(x object) { x["level"] = "summary" })
		return errors.Join(change(name), change(filepath.Join(filepath.Dir(name), "requests", filepath.Base(name))))
	}
	for name, x := range map[string]struct {
		to    string
		spoil func(name string) error
	}{
		"gone, summary":       {"summary", os.Remove},
		"gone, excerpt":       {"excerpt", os.Remove},
		"gone, full":          {"full", os.Remove},
		"other copy, summary": {"summary", edit(func(x object) { x["sha256"] = strings.Repeat("0", 64) })},
		"other level":         {"summary", lower},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			const secret = "只在高级别说过的话"
			l := newTalks(t, "full")
			one := int64(1)
			l.partner.says = func(int, model.Request) (model.Response, error) {
				return model.Response{Text: secret, Model: "partner", RequestID: "synthetic", Usage: &one}, nil
			}
			task := l.talk("discussions", l.topic("d1", "怎么看？")).Discussion.TaskID
			l.answered(task)
			list, e := filepath.Glob(l.work + "/egress/full-*.json")
			must(t, e)
			if len(list) != 1 {
				t.Fatal(list)
			}
			must(t, x.spoil(list[0]))
			l.allow(x.to, "model_call", "read_summary", "read_excerpt")
			for _, id := range []string{"m1", "m2"} {
				l.call("discussions/"+task+"/messages", object{"request_id": id, "text": "再说一次"})
				time.Sleep(100 * time.Millisecond)
				l.rests(task)
				if v := l.talk("discussions/"+task, nil).Discussion; len(l.partner.sent()) != 1 || v.State.State != "blocked" || !strings.Contains(v.State.Detail, "egress/"+filepath.Base(list[0])) {
					t.Fatal(len(l.partner.sent()), string(encoded(v.State)))
				}
			}
			staged, e := filepath.Glob(l.work + "/egress/ctx-*/content.json")
			must(t, e)
			for _, name := range staged {
				if strings.Contains(string(contents(t, name)), secret) {
					t.Fatal(name, "repeats it")
				}
			}
		})
	}
}

// The record of a turn that read a complete copy has to say which one. Otherwise nobody
// would look for its receipt.
func TestCopyWithoutName(t *testing.T) {
	t.Parallel()
	for name, x := range map[string]struct {
		to     string
		change func(shown object)
	}{
		"no id, summary":     {"summary", func(x object) { delete(x, "copy_id") }},
		"no id, excerpt":     {"excerpt", func(x object) { x["copy_id"] = nil }},
		"no digest, summary": {"summary", func(x object) { delete(x, "copy_sha256") }},
		"no digest, full":    {"full", func(x object) { x["copy_sha256"] = "" }},
		"a copy below full":  {"summary", func(x object) { x["level"] = "summary" }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			const secret = "只在高级别说过的话"
			l := newTalks(t, "full")
			one := int64(1)
			l.partner.says = func(int, model.Request) (model.Response, error) {
				return model.Response{Text: secret, Model: "partner", RequestID: "synthetic", Usage: &one}, nil
			}
			task := l.talk("discussions", l.topic("d1", "怎么看？")).Discussion.TaskID
			job := l.answered(task).Turns[0].JobID
			file := "jobs/" + job + "/job.json"
			must(t, edit(func(y object) { x.change(y["args"].(object)["shown"].(object)) })(l.work+"/"+file))
			l.allow(x.to, "model_call", "read_summary", "read_excerpt")
			for path, in := range map[string]any{"discussions/" + task + "/messages": object{"request_id": "m1", "text": "再说一次"}, "discussions/" + task: nil} {
				code, got := l.call(path, in)
				if y := unpack[struct {
					Error problem
					File  string
					Job   string `json:"job_id"`
				}](t, got); code != 409 || y.Error.Code != "damaged" || y.File != file || y.Job != job {
					t.Error(path, code, string(got))
				}
			}
			l.call("tasks/"+task+"/resume", object{"request_id": "go", "body": object{}})
			time.Sleep(200 * time.Millisecond)
			if l.rests(task); len(l.partner.sent()) != 1 {
				t.Error("something was sent", string(encoded(l.partner.sent()[1].Messages)))
			}
		})
	}
}

// edit changes a file as its fields.
func edit(change func(object)) func(string) error {
	return func(name string) error {
		b, e := os.ReadFile(name)
		if e != nil {
			return e
		}
		var x object
		if e = json.Unmarshal(b, &x); e != nil {
			return e
		}
		change(x)
		b, e = json.Marshal(x)
		return errors.Join(e, os.WriteFile(name, b, 0600))
	}
}

// The run is gone when the core starts. What was said and shown is still there, with
// what cannot be checked, and nothing goes out until the run is back.
func TestDiscussionWithoutItsRun(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	opening := l.topic("d1", "怎么看？", l.about("coefficient", "x"), l.about("record", "c00650"))
	task := l.talk("discussions", opening).Discussion.TaskID
	was := l.answered(task)
	path, later := "discussions/"+task+"/messages", object{"request_id": "m1", "text": "还没有送出"}
	l.cut("discussion-event", path, later)
	fresh := l.topic("d2", "没有送出的第一句")
	l.cut("discussion-requested", "discussions", fresh)
	sends := l.sends()
	back := away(t, filepath.Join(l.runs, l.base))
	l.restart()
	var list struct {
		Discussions []discussionLine
		Damaged     []lostTalk
	}
	l.ask("discussions?study=t01&synthetic=true", nil, &list)
	if len(list.Discussions) != 2 || len(list.Damaged) != 0 || list.Discussions[0].Unsent != 1 || list.Discussions[1].Unsent != 1 {
		t.Fatal(string(encoded(list)))
	}
	for _, x := range list.Discussions {
		code, got := l.call("discussions/"+x.TaskID, nil)
		v := unpack[struct {
			Discussion struct {
				discussionView
				Missing []string `json:"missing_runs"`
			}
		}](t, got).Discussion
		if last := v.Messages[len(v.Messages)-1]; code != 200 || last.State != "unsent" || last.Request == nil || !strings.Contains(last.Reason, "运行找不到") || !slices.Equal(v.Missing, []string{l.base}) {
			t.Fatal(code, string(got))
		}
		if x.TaskID == task && (v.Messages[0].State != "sent" || !reflect.DeepEqual(v.Turns[0], was.Turns[0]) || !reflect.DeepEqual(v.Materials, was.Materials) || v.Messages[1].Text != "还没有送出") {
			t.Fatal(string(got))
		}
	}
	var old struct {
		State    string
		Material agent.Kept
	}
	l.ask("discussions/"+task+"/materials?version=1&item=1", nil, &old)
	if old.State != "missing" || old.Material != was.Materials[0].Items[1] {
		t.Fatalf("%+v", old)
	}
	calls := len(l.partner.sent())
	l.refused(409, "unsent", path, later)
	l.refused(409, "unsent", "discussions", fresh)
	if v := l.talk("discussions", opening).Discussion; v.Messages[0].State != "sent" || len(l.partner.sent()) != calls || !reflect.DeepEqual(l.sends(), sends) {
		t.Fatal(string(encoded(v)))
	}
	back()
	l.restart()
	l.talk(path, later)
	if v := l.answered(task); v.Messages[1].State != "sent" || len(l.partner.sent()) != calls+1 || !reflect.DeepEqual(l.sends(), sends) {
		t.Fatal(string(encoded(v)))
	}
	if x := l.talk("discussions/"+task, nil); len(x.Discussion.Turns) != 2 || slices.ContainsFunc(l.sends(), func(x session.Event) bool { return x.Pos.Discussion == nil }) {
		t.Fatal(string(encoded(x)))
	}
}
