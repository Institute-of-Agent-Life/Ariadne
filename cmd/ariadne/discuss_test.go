package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

type talkView struct {
	Discussion struct {
		TaskID   string `json:"task_id"`
		Messages []struct {
			ID      string `json:"message_id"`
			Text    string
			State   string
			Turn    string `json:"job_id"`
			Request json.RawMessage
		}
		Materials []struct{ Version int }
		Turns     []struct{ Text string }
	}
}

// sends are the messages that the research journal of the study has.
func (f *jobFixture) sends(t *testing.T) []session.Event {
	t.Helper()
	out := []session.Event{}
	log, e := (&session.Store{Workspace: f.work, Study: refs.Study{ID: "t01", Synthetic: true}}).Events()
	require(t, e)
	for _, x := range log {
		if x.Type == "discuss_send" {
			out = append(out, x)
		}
	}
	return out
}

// useInstrumented gives the grants of the channel to the program with the stops in
// it, which is another executor.
func (f *taskFixture) useInstrumented(t *testing.T) {
	t.Helper()
	quit(t, f.api)
	instrument(t, f.jobFixture)
	f.api = f.serve(t)
	var a agent.Access
	f.task(t, &a, "probe", "-channel", f.channel, "-study", "t01", "-synthetic", "true")
	f.fp = a.Executor
	p, e := policy.Current(f.Jobs(), refs.Study{ID: "t01", Synthetic: true})
	require(t, e)
	ch := p.Channels["local"]
	ch.Fingerprint = f.fp
	p.Channels["local"] = ch
	for i := range p.Grants {
		p.Grants[i].Fingerprint = f.fp
	}
	require(t, policy.Publish(f.Jobs(), p, true, p.Version))
}

// unsentWithoutRun starts another core while the archive lacks the run. It knows of
// the discussion only what is in the workspace.
func (f *taskFixture) unsentWithoutRun(t *testing.T, id, text, route string, body any) {
	t.Helper()
	run := filepath.Join(f.runs, f.base)
	require(t, os.Rename(run, run+"-away"))
	defer func() { require(t, os.Rename(run+"-away", run)) }()
	api := f.serve(t)
	defer quit(t, api)
	var list struct {
		Discussions []struct {
			TaskID string `json:"task_id"`
			Unsent int
		}
	}
	api.ask(t, 200, "discussions?study=t01&synthetic=true", nil, &list)
	found := false
	for _, d := range list.Discussions {
		if d.Unsent == 0 {
			continue
		}
		var got talkView
		api.ask(t, 200, "discussions/"+d.TaskID, nil, &got)
		last := got.Discussion.Messages[len(got.Discussion.Messages)-1]
		if last.ID != id || last.Text != text || last.State != "unsent" || string(encodeTest(last.Request)) != string(encodeTest(body)) {
			t.Fatalf("%+v", last)
		}
		found = true
		var old struct {
			State    string
			Material struct{ Content string }
		}
		api.ask(t, 200, "discussions/"+d.TaskID+"/materials?version=1&item=0", nil, &old)
		if old.State != "missing" || old.Material.Content == "" {
			t.Fatalf("%+v", old)
		}
	}
	if !found {
		t.Fatal(id, "is not in the list", list)
	}
	api.refused(t, 409, "unsent", route, body)
}

// The core is killed after each step of a discussion and of a later message. The
// next core finds the whole message in the workspace. Whoever sends it again, also
// twice at once, sends it to the model once, and it is no new activity.
func TestDiscussAfterKill(t *testing.T) {
	t.Parallel()
	f := taskSetup(t)
	f.share(t)
	f.useInstrumented(t)
	f.qualify(t)
	tools := []string{"describe_run", "describe_unit", "propose", "preview", "request_run", "contrast", "note", "suggest"}
	reply := obj{"expect": obj{"tools": tools, "contains": "问"}, "response": obj{"text": "好的。", "tool_calls": []any{}, "usage": obj{"input_tokens": 1, "output_tokens": 1}, "request_id": "synthetic-talk"}}
	turns := []obj{}
	for range 4 {
		turns = append(turns, reply)
	}
	require(t, os.WriteFile(f.script, encodeTest(obj{"synthetic": true, "turns": turns}), 0600))
	quit(t, f.api)
	v, e := baseline.OpenVerified(filepath.Join(f.runs, f.base))
	require(t, e)
	run := v.RunSHA256()
	v.Close()
	x := f.input("", "")
	columns := obj{"key": x.Fields.Key, "account": x.Fields.Account, "text": x.Fields.Text, "label": x.Fields.Label, "relations": x.Fields.Relations}
	chosen := obj{"id": f.selection, "sha256": fmt.Sprintf("%x", sha256.Sum256(data(t, filepath.Join(f.work, "selections", f.selection, "selection.json"))))}
	material := obj{"kind": "coefficient", "run": f.base, "run_sha256": run, "id": "x", "label": "合成"}
	for _, stage := range []string{"requested", "task", "materials", "breakpoint", "event", "input"} {
		first := obj{"request_id": "open-" + stage, "selection": chosen, "channel": "local", "fields": columns, "materials": []any{material}, "question": "先问一句：" + stage, "by": "tester"}
		later := obj{"request_id": "more-" + stage, "text": "再问一句：" + stage, "materials": []any{material}, "materials_base": 1}
		task := ""
		for _, body := range []obj{first, later} {
			id, route, text := body["request_id"].(string), "discussions", first["question"]
			other := obj{}
			for k, v := range body {
				other[k] = v
			}
			if task != "" {
				if stage == "task" || stage == "breakpoint" {
					continue // only the first message has these
				}
				route, text = "discussions/"+task+"/messages", later["text"]
				other["text"] = "别的话"
			} else {
				other["question"] = "别的话"
			}
			before := f.sends(t)
			f.killedAt(t, "discussion-"+stage, route, body)
			half := f.sends(t)
			if n := len(half) - len(before); n != map[bool]int{true: 1, false: 0}[stage == "event" || stage == "input"] {
				t.Fatal(id, n)
			}
			if stage == "event" {
				f.unsentWithoutRun(t, id, text.(string), route, body)
				if n := f.sends(t); !reflect.DeepEqual(n, half) {
					t.Fatal(id, "another activity", len(n))
				}
			}
			api := f.serve(t)
			var got talkView
			if task == "" {
				var list struct {
					Discussions []struct {
						TaskID   string `json:"task_id"`
						Question string
					}
				}
				api.ask(t, 200, "discussions?study=t01&synthetic=true", nil, &list)
				for _, d := range list.Discussions {
					if d.Question == text {
						task = d.TaskID
					}
				}
			}
			api.ask(t, 200, "discussions/"+task, nil, &got)
			last := got.Discussion.Messages[len(got.Discussion.Messages)-1]
			if last.ID != id || last.Text != text || (last.State == "unsent") != (stage != "input") {
				t.Fatalf("%s: %+v", id, last)
			}
			if stage != "input" && string(encodeTest(last.Request)) != string(encodeTest(body)) {
				t.Fatal("another request", string(last.Request))
			}
			api.refused(t, 409, "conflict", route, other)
			var answers [2]json.RawMessage
			done, differs := make(chan int, 2), make(chan int, 1)
			require(t, f.Jobs().Locked(func() error {
				for i := range answers {
					go func() {
						code, _ := api.call(route, body, &answers[i])
						done <- code
					}()
				}
				go func() {
					code, _ := api.call(route, other, nil)
					differs <- code
				}()
				time.Sleep(200 * time.Millisecond) // they come while somebody else has the lock
				return nil
			}))
			if x, y, z := <-done, <-done, <-differs; x != 200 || y != 200 || z != 409 {
				t.Fatal(id, x, y, z, string(answers[0]), string(answers[1]))
			}
			until(t, "the answer", func() bool {
				got = talkView{}
				api.ask(t, 200, "discussions/"+task, nil, &got)
				m := got.Discussion.Messages
				return m[len(m)-1].State == "sent" && len(got.Discussion.Turns) == len(m) && got.Discussion.Turns[len(m)-1].Text != ""
			})
			after := f.sends(t)
			if len(after) != len(before)+1 || !reflect.DeepEqual(after[:len(half)], half) || !strings.HasSuffix(after[len(after)-1].RequestID, stage) || len(got.Discussion.Materials) != len(got.Discussion.Messages) {
				t.Fatalf("%s: %+v", id, got)
			}
			api.ask(t, 200, route, body, nil)
			quit(t, api)
			if len(f.sends(t)) != len(after) {
				t.Fatal(id, "a repeated request is an activity")
			}
		}
	}
}
