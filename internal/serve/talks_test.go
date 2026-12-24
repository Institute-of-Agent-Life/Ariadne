package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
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
