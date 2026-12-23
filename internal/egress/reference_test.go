package egress

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"maps"
	"os"
	"strings"
	"testing"
	"time"
)

func task(t *testing.T, s *jobs.Store, id, study string) {
	must(t, s.Locked(func() error {
		return s.Task(jobs.Task{ID: id, Study: study, Synthetic: jobs.Synthetic, Channel: "fake", By: "synthetic"})
	}))
}
func inputRef(t *testing.T, s *jobs.Store, id, text string) Reference {
	t.Helper()
	key, e := RecordInput(s, id, "synthetic", text)
	must(t, e)
	return Reference{Kind: "input", TaskID: id, ID: key}
}
func makeReply(t *testing.T, s *jobs.Store, id, task string, ctx Record, alter func([]byte) []byte) Reference {
	t.Helper()
	b := jobs.Binding{Kind: "model_turn", RequestID: id, TaskID: task, ContextID: ctx.ID, ContextSHA256: ctx.SHA256, Executor: ctx.Recipient, OriginStep: id, StepKey: id}
	j, e := s.ExecuteExternal(b, func(j *jobs.Job) error {
		if e := s.Accept(j.ID, "provider-1"); e != nil {
			return e
		}
		text := "核對完成"
		usage := int64(1)
		x := jobs.Turn{Schema: "ariadne.turn/v1", JobID: j.ID, TaskID: j.TaskID, RequestID: j.RequestID, ContextID: j.ContextID, ContextSHA256: j.ContextSHA256, Channel: ctx.Channel, Provider: "provider-1", At: time.Now().UTC(), Response: response{Text: text, ToolCalls: []jobs.ToolCall{}}, Usage: &usage}
		x.Model.Requested = "fixture"
		x.Model.Reported = "fixture"
		raw := jsonBytes(x)
		if alter != nil {
			raw = alter(raw)
		}
		dir := "tasks/" + task + "/turns"
		if e := s.Root.MkdirAll(dir, 0700); e != nil {
			return e
		}
		if e := s.Root.WriteFile(dir+"/"+j.ID+".json", raw, 0600); e != nil {
			return e
		}
		digest := hash(raw)
		if id == "unsigned" {
			digest = ""
		}
		return s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded", ReplySHA256: digest})
	})
	must(t, e)
	return Reference{Kind: "reply", ID: j.ID}
}

var template = Reference{Kind: "template", ID: "system"}

func TestReferences(t *testing.T) {
	c := fixture(t)
	s := workspace(t)
	task(t, s, "task", "t01")
	task(t, s, "foreign", "another")
	// The service checks the job records when it starts. The replies below have
	// no metering, so the selections come first.
	ex := selectText(t, s, c, pick{"c00001", 2, 4})
	diff := selectText(t, s, c, pick{"c00002", 2, 4})
	in := inputRef(t, s, "task", "核對單位")
	report := Report{Run: c.run.ID, Units: []string{"01-2025-03"}}
	pub, e := c.Publish(s, "table", summary, report)
	must(t, e)
	previous := Reference{Kind: "published", ID: pub.ID}
	answer := makeReply(t, s, "turn", "task", pub, nil)
	state := Reference{Kind: "status", ID: answer.ID}
	refs := []Reference{template, in, answer, state, previous}
	stage := func(id string, a Access, refs ...Reference) Record {
		t.Helper()
		rec, e := c.Stage(s, id, a, refs)
		must(t, e)
		return rec
	}
	deny := func(id string, a Access, refs ...Reference) {
		t.Helper()
		if _, e := c.Stage(s, id, a, refs); !errors.Is(e, ErrRestricted) {
			t.Fatalf("%s: %v", id, e)
		}
		if _, e := s.Root.Stat("egress/" + id); !os.IsNotExist(e) {
			t.Fatalf("visible %s", id)
		}
	}
	rec := stage("combined", summary, refs...)
	want := jsonBytes([]any{instructions, "核對單位", map[string]any{"text": "核對完成", "tool_calls": []any{}}, map[string]any{"job_id": answer.ID, "kind": "model_turn", "exec": "exited", "outcome": "succeeded", "waiting": nil}, json.RawMessage(read(t, s, content(pub.ID)))})
	if !bytes.Equal(want, read(t, s, content(rec.ID))) || hash(want) != rec.SHA256 || rec.Bytes != len(want) {
		t.Fatal(string(want))
	}
	for _, name := range []string{"tasks/task/inputs/" + in.ID + ".json", "tasks/task/turns/" + answer.ID + ".json", "jobs/" + answer.ID + "/job.json", content(pub.ID), receipt(pub.ID), content(rec.ID), receipt(rec.ID), ledger(summary.Recipient)} {
		t.Logf("EXAMPLE %s %s", name, read(t, s, name))
	}
	stage("other-status", other, state)
	for _, u := range []struct{ name, value string }{{"object", `{"tokens":1}`}, {"string", `"1"`}, {"fraction", "1.2"}, {"negative", "-1"}, {"missing", ""}, {"null", "null"}} {
		t.Run("usage-"+u.name, func(t *testing.T) {
			id := "usage-" + u.name
			ref := makeReply(t, s, id, "task", pub, func(raw []byte) []byte {
				if u.value == "" {
					return bytes.Replace(raw, []byte(`"usage":1,`), nil, 1)
				}
				return bytes.Replace(raw, []byte(`"usage":1`), []byte(`"usage":`+u.value), 1)
			})
			if u.value == "null" {
				stage(id, summary, ref)
			} else {
				deny(id, summary, ref)
			}
		})
	}
	deny("nested", summary, Reference{Kind: "published", ID: "combined"})
	deny("recipient", other, previous)
	deny("wrong-job", other, answer)
	deny("missing", summary, Reference{Kind: "published", ID: "not-published"})
	deny("denied", summary, Reference{Kind: "published", ID: "recipient"})
	deny("unknown", summary, Reference{Kind: "file", ID: "stat"})
	deny("attached", summary, Reference{Kind: "template", ID: "system", Seed: "927,1"})
	deny("foreign-input", summary, inputRef(t, s, "foreign", "hello"))
	alien := makeReply(t, s, "other-turn", "foreign", pub, nil)
	deny("foreign-job", summary, alien)
	deny("foreign-status", summary, Reference{Kind: "status", ID: alien.ID})
	deny("unsigned", summary, makeReply(t, s, "unsigned", "task", pub, nil))
	for i, mutate := range []func([]byte) []byte{
		func(b []byte) []byte { return bytes.Replace(b, []byte(`"response":`), []byte(`"RESPONSE":`), 1) },
		func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"request_id":`), []byte(`"bad":1,"request_id":`), 1)
		},
		func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"response":`), []byte(`"response":{},"response":`), 1)
		},
		func(b []byte) []byte { return bytes.Replace(b, []byte(`,"tool_calls":[]`), nil, 1) },
		func(b []byte) []byte { return bytes.Replace(b, []byte(`"provider-1"`), []byte(`"provider-2"`), 1) },
		func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"context_id":"table"`), []byte(`"context_id":"changed"`), 1)
		},
	} {
		id := fmt.Sprintf("mutated-%d", i)
		deny(id, summary, makeReply(t, s, id, "task", pub, mutate))
	}
	for _, raw := range []string{`{"run":"base","n":999}`, `{"coefficient":9}`, `{"units":[{"members":{}}]}`, `{"added":1}`, `{"labels":[]}`, `{"removed":2}`} {
		if json.Unmarshal([]byte(raw), &Report{}) == nil {
			t.Fatal(raw)
		}
	}
	if json.Unmarshal([]byte(`{"kind":"input","content":"raw"}`), &Reference{}) == nil {
		t.Fatal("raw content")
	}
	for i, path := range []string{"tasks/task/inputs/" + in.ID + ".json", "tasks/task/turns/" + answer.ID + ".json"} {
		orig := read(t, s, path)
		changed := bytes.Replace(orig, []byte("核對"), []byte("更改"), 1)
		must(t, s.Root.WriteFile(path, changed, 0600))
		deny(fmt.Sprint("changed-", i), summary, []Reference{in, answer}[i])
		must(t, s.Root.WriteFile(path, orig, 0600))
		stage(fmt.Sprint("restored-", i), summary, []Reference{in, answer}[i])
	}
	bad := pub
	bad.SHA256 = hash(nil)
	deny("wrong-hash", summary, makeReply(t, s, "hash", "task", bad, nil))

	must(t, s.Root.Remove(receipt(pub.ID)))
	deny("missing-context", summary, answer)
	if restored, err := c.Publish(s, pub.ID, summary, report); err != nil || restored != pub {
		t.Fatal(restored, err)
	}
	stage("again", summary, answer)
	full := summary
	full.Level = "full"
	fp, e := c.Publish(s, "full", full, report)
	must(t, e)
	deny("full-published", full, Reference{Kind: "published", ID: fp.ID})
	fa := makeReply(t, s, "full-turn", "task", fp, nil)
	deny("full-summary", summary, fa)
	stage("full-ok", full, fa)
	grant(t, s, c, ex, 1)
	ep, e := c.Publish(s, "excerpt", ex, report)
	must(t, e)
	if b := string(read(t, s, content(ep.ID))); !strings.Contains(b, `"text":"我就"`) || strings.Contains(b, "没问") {
		t.Fatal(b)
	}
	ea := makeReply(t, s, "ex-turn", "task", ep, nil)
	prev := Reference{Kind: "published", ID: ep.ID}
	grant(t, s, c, ex, 0)
	deny("full-excerpt", ex, fa)
	grant(t, s, c, ex, 1)
	for i, ref := range []Reference{ea, prev} {
		id := fmt.Sprintf("inherit-%d-", i)
		deny(id+"level", summary, ref)
		deny(id+"spent", ex, ref)
		grant(t, s, c, diff, 0)
		deny(id+"different", diff, ref)
		grant(t, s, c, ex, 0)
		p, e := policy.Current(s, ex.owner())
		must(t, e)
		p.Grants[0].ExpiresAt = time.Now().Add(-time.Hour)
		must(t, policy.Publish(s, p, true, p.Version))
		deny(id+"expired", ex, ref)
		p.Grants = nil
		must(t, policy.Publish(s, p, true, p.Version+1))
		deny(id+"revoked", ex, ref)
		if again, e := c.Publish(s, "excerpt", ex, report); e != nil || again != ep {
			t.Fatal("retry", e)
		}
		fresh := ex
		fresh.GrantID = id + "new"
		grant(t, s, c, fresh, 1)
		stage(id+"ok", fresh, ea, prev)
		stage(id+"ok", fresh, ea, prev)
		deny(id+"once", fresh, ref)
		grant(t, s, c, ex, 1)
	}
}

func TestRejectionAndNames(t *testing.T) {
	c := fixture(t)
	s := workspace(t)
	task(t, s, "task", "t01")
	for _, id := range []string{"ledger", "Ledger", "requests", "REQUESTS", "x.json", ".tmp-a", "A"} {
		if _, e := c.Stage(s, id, summary, []Reference{template}); e == nil {
			t.Error(id)
		}
	}
	if _, e := c.Stage(s, "safe", summary, []Reference{template}); e != nil {
		t.Fatal(e)
	}
	b := read(t, s, content("safe"))
	r := Report{Run: c.run.ID, Units: []string{"01-2025-03"}}
	publish(t, c, s, "one", summary, r)
	publish(t, c, s, "two", other, r)
	if !bytes.Equal(b, read(t, s, content("safe"))) {
		t.Error("copy overwritten")
	}
	if _, e := c.Stage(s, "safe", summary, []Reference{template}); e != nil {
		t.Fatal(e)
	}
	if files, e := visibleFiles(s, "egress/safe"); e != nil || len(files) != 1 || files[0] != "content.json" {
		t.Fatal(files, e)
	}
	bad := summary
	bad.Level = "短句甲"
	if _, e := c.Stage(s, "unsafe", bad, []Reference{template}); e == nil {
		t.Fatal("bad level")
	}
	if _, e := s.Root.Stat(receipt("unsafe")); !os.IsNotExist(e) {
		t.Error("wrote invalid level")
	}
	first, second := inputRef(t, s, "task", "短句"), inputRef(t, s, "task", "甲")
	if _, e := c.Stage(s, "split", summary, []Reference{first, second}); e == nil {
		t.Fatal("split text")
	}
	if _, e := c.Stage(s, "safe-split", summary, []Reference{first, inputRef(t, s, "task", "乙")}); e != nil {
		t.Fatal(e)
	}
}

func TestRejectedBodies(t *testing.T) {
	c := fixture(t)
	s := workspace(t)
	task(t, s, "task", "t01")
	refs := []Reference{template}
	_, e := c.Stage(s, "valid", summary, refs)
	must(t, e)
	before := snapshot(t, s)
	bad := summary
	bad.Level = "短句甲"
	result, e := c.Stage(s, "invalid", bad, refs)
	if e == nil || !maps.Equal(before, snapshot(t, s)) || strings.Contains(e.Error()+string(jsonBytes(result)), bad.Level) {
		t.Fatal("invalid metadata disclosed")
	}
	for i, split := range [][3]string{{"短句", "甲", "乙"}, {"c00", "001", "000"}, {"没问我就", "把内容改", "試驗"}} {
		first := inputRef(t, s, "task", split[0])
		for j, suffix := range split[1:] {
			id := fmt.Sprintf("pair-%d-%d", i, j)
			second := inputRef(t, s, "task", suffix)
			rec, e := c.Stage(s, id, summary, []Reference{first, second})
			if j == 0 {
				if !errors.Is(e, ErrRestricted) || rec.Passed || bytes.Contains(read(t, s, receipt(id)), []byte(split[0]+suffix)) {
					t.Fatal(id)
				}
				if _, e = s.Root.Stat(content(id)); !os.IsNotExist(e) {
					t.Fatal("visible", id)
				}
			} else {
				must(t, e)
			}
		}
	}
}

// A reviewer is told what Ariadne wrote about a stopped step and which proposal
// it is for, but only for its own study and only as it was recorded.
func TestRiskReference(t *testing.T) {
	c := fixture(t)
	s := workspace(t)
	save := func(name string, v any) {
		t.Helper()
		must(t, s.Locked(func() error { return s.SaveLocked(name, v) }))
	}
	proposal := Proposal{SHA256: strings.Repeat("1", 64), Scope: "group", Changes: []string{"unit"}, Purpose: "核對", Reason: "模型提出"}
	c.Proposal = func(string) (Proposal, error) { return proposal, nil }
	args := json.RawMessage(`{"scope":"batch"}`)
	edit := func(job string, change func(*jobs.Job)) {
		t.Helper()
		j, e := s.Get(job)
		must(t, e)
		change(j)
		save("jobs/"+job+"/job.json", j)
	}
	step := func(id, study string) string {
		t.Helper()
		must(t, s.Locked(func() error {
			return s.Task(jobs.Task{ID: "task-" + id, Study: study, Synthetic: jobs.Synthetic, Goal: "核對單位", Channel: "fake", By: "synthetic"})
		}))
		// Only a turn can make a call. What counts here is its record.
		j := &jobs.Job{Schema: "ariadne.job/v1", ID: jobs.ID(id), Exec: "registered", Waiting: "paused", Binding: jobs.Binding{Kind: "tool_call", TaskID: "task-" + id, RequestID: id, StepKey: id, OriginStep: id, Executor: summary.Recipient, Tool: "propose", Args: args, ArgumentsSHA256: hash(args), Proposal: "prop-" + id, ContentSHA256: strings.Repeat("1", 64)}}
		save("jobs/"+j.ID+"/job.json", j)
		save("policy/risks/"+j.ID+".json", map[string]string{"job_id": j.ID, "action": "propose", "evidence": "同文過多", "plan": "繼續", "alternative": "縮小"})
		return j.ID
	}
	stage := func(id, job string) (string, error) {
		rec, e := c.Stage(s, id, summary, []Reference{{Kind: "risk", ID: job}})
		if e != nil {
			if !errors.Is(e, ErrRestricted) {
				t.Fatal(id, e)
			}
			return "", e
		}
		return string(read(t, s, content(rec.ID))), nil
	}
	mine := step("mine", "t01")
	told, e := stage("told", mine)
	must(t, e)
	for _, word := range []string{"同文過多", "縮小", "模型提出", "propose", "group", "batch"} {
		if !strings.Contains(told, word) {
			t.Error("missing", word, told)
		}
	}
	if strings.Contains(told, "核對單位") {
		t.Error("told about the rest of the task", told)
	}
	// Work for an assistant or a service is described by what it is told to do.
	said, e := RecordInput(s, "task-mine", "synthetic", "重算這一組。")
	must(t, e)
	rec, e := c.Stage(s, "handed", summary, []Reference{{Kind: "input", TaskID: "task-mine", ID: said}})
	must(t, e)
	for kind, bind := range map[string]func(*jobs.Job){
		"assist": func(j *jobs.Job) { j.InstructionSHA256 = rec.SHA256 },
		"yuki":   func(j *jobs.Job) { j.ContextSHA256 = rec.SHA256 },
	} {
		job := step(kind, "t01")
		edit(job, func(j *jobs.Job) { j.Kind, j.Proposal, j.Args = kind, "", nil; bind(j) })
		if told, e := stage("told-"+kind, job); e != nil || !strings.Contains(told, "重算這一組。") || strings.Contains(told, "核對單位") {
			t.Error(kind, e, told)
		}
		edit(job, func(j *jobs.Job) { j.InstructionSHA256, j.ContextSHA256 = hash(nil), hash(nil) })
		if told, e := stage("lost-"+kind, job); e == nil {
			t.Error("told without the instruction", kind, told)
		}
	}
	if _, e = stage("foreign", step("foreign", "another")); e == nil {
		t.Error("told about another study")
	}
	for id, kind := range map[string]jobs.StudyKind{"twin": jobs.Real, "earlier": jobs.Unsaid} {
		job := step(id, "t01")
		save("tasks/task-"+id+"/task.json", jobs.Task{ID: "task-" + id, Study: "t01", Synthetic: kind, Goal: "核對單位", Channel: "fake", By: "synthetic"})
		if _, e = c.Stage(s, "risk-"+id, summary, []Reference{{Kind: "risk", ID: job}}); !errors.Is(e, ErrRestricted) || errors.Is(e, jobs.ErrUnverified) != (id == "earlier") {
			t.Error("told about the study with the same id", id, e)
		}
	}
	if _, e = stage("none", "job-none"); e == nil {
		t.Error("told about no job")
	}
	for name, change := range map[string]func(){
		"other-job":         func() { save("policy/risks/"+mine+".json", map[string]string{"job_id": "job-other"}) },
		"changed-proposal":  func() { proposal.SHA256 = strings.Repeat("2", 64) },
		"broken-proposal":   func() { c.Proposal = func(string) (Proposal, error) { return proposal, errors.New("broken") } },
		"no-proposal":       func() { c.Proposal = nil },
		"changed-arguments": func() { edit(mine, func(j *jobs.Job) { j.Args = json.RawMessage(`{"scope":"group"}`) }) },
		"restricted": func() {
			save("policy/risks/"+mine+".json", map[string]string{"job_id": mine, "plan": "没问我就把内容改了，想要自己选。"})
		},
	} {
		risk, job, was, reader := read(t, s, "policy/risks/"+mine+".json"), read(t, s, "jobs/"+mine+"/job.json"), proposal, c.Proposal
		change()
		if _, e = stage(name, mine); e == nil {
			t.Error("told", name)
		}
		save("policy/risks/"+mine+".json", json.RawMessage(risk))
		save("jobs/"+mine+"/job.json", json.RawMessage(job))
		proposal, c.Proposal = was, reader
	}
	if _, e = stage("again", mine); e != nil {
		t.Fatal(e)
	}
}
