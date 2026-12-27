package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

type taskFixture struct {
	*jobFixture
	dir, channel, script, selection, fp string
	api                                 apiClient
}

// task runs the real command and reads its single JSON object.
func (f *taskFixture) task(t *testing.T, dst any, args ...string) {
	t.Helper()
	c := f.command(append([]string{"task"}, args...)...)
	c.Stderr = nil
	raw, e := c.Output()
	var failed *exec.ExitError
	if errors.As(e, &failed) {
		t.Fatalf("%v: %s", args, failed.Stderr)
	}
	require(t, e)
	d := json.NewDecoder(bytes.NewReader(raw))
	require(t, d.Decode(dst))
	if d.More() {
		t.Fatalf("more than one value: %s", raw)
	}
}
func (f *taskFixture) write(t *testing.T, name string, v any) string {
	t.Helper()
	file := filepath.Join(f.dir, name)
	require(t, os.WriteFile(file, encodeTest(v), 0600))
	return file
}
func (f *taskFixture) play(t *testing.T, name string, replace ...string) {
	t.Helper()
	raw := string(data(t, "../../examples/p04-agents/"+name))
	require(t, os.WriteFile(f.script, []byte(strings.NewReplacer(replace...).Replace(raw)), 0600))
}

// taskSetup does the researcher's part: a selection, a policy and a budget.
func taskSetup(t *testing.T) *taskFixture {
	t.Helper()
	f := &taskFixture{jobFixture: jobSetup(t, nil), dir: t.TempDir()}
	f.script = filepath.Join(f.dir, "script.json")
	f.play(t, "capability/model_pass.json")
	f.channel = f.write(t, "channel.json", model.Settings{ID: "local", Provider: "fake", Model: policy.Model{Vendor: "synthetic", Name: "fixture", Version: "1"}, Script: f.script})
	api := f.serve(t)
	f.api = api
	var made struct {
		ID string `json:"id"`
	}
	status, e := api.call("selections", map[string]any{"request_id": strings.Repeat("a", 32), "context": lineage.Context{Study: "t01", Branch: "base", Run: f.base, Map: "tree", Object: lineage.Object{Kind: "coefficient", ID: "x"}, Sample: []string{}}, "items": []any{map[string]any{"run": f.base, "record": "c00650", "start": 0, "end": 1}}, "note": "synthetic"}, &made)
	require(t, e)
	if status != 200 && status != 201 || made.ID == "" {
		t.Fatal(status, made)
	}
	f.selection = made.ID

	var a agent.Access
	f.task(t, &a, "probe", "-channel", f.channel, "-study", "t01", "-synthetic", "true")
	if !a.Found.Passed || a.Authorized.Passed || a.SamplePassed.Passed {
		t.Fatal(string(encodeTest(a)))
	}
	f.fp = a.Executor
	v, e := baseline.OpenVerified(filepath.Join(f.runs, f.base))
	require(t, e)
	defer v.Close()
	wide := policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: v.RunSHA256(), Scopes: []string{"group", "batch"}}
	for _, x := range v.Manifest.Files {
		if x.Role == "script" {
			wide.Scripts = append(wide.Scripts, x.SHA256)
		}
	}
	chosen := wide
	chosen.Selection = f.selection
	file := data(t, filepath.Join(f.work, "selections", f.selection, "selection.json"))
	chosen.SelectionSHA256 = fmt.Sprintf("%x", sha256.Sum256(file))
	p := policy.Policy{Study: "t01", Synthetic: jobs.Synthetic, Channels: map[string]policy.Channel{"local": {Fingerprint: f.fp, Autonomy: "trial", Egress: "summary"}}}
	for _, action := range []string{"model_call", "read_summary", "propose", "preview", "run_derived"} {
		for name, o := range map[string]policy.Object{"wide": wide, "chosen": chosen} {
			p.Grants = append(p.Grants, policy.Grant{ID: name + "-" + action, Fingerprint: f.fp, Action: action, Object: o, ExpiresAt: time.Now().Add(time.Hour)})
		}
	}
	require(t, policy.Publish(f.Jobs(), p, true, 0))
	b, e := budget.Current(f.Jobs())
	require(t, e)
	b.Prices = map[string]int64{"local/model_call": 1000}
	require(t, budget.Publish(f.Jobs(), b, true, b.Version))
	return f
}

func (f *taskFixture) input(id, goal string) taskInput {
	return taskInput{RequestID: id, Study: "t01", Base: f.base, Fields: egress.Fields{Key: "comment_id", Account: "account", Text: "text", Label: "label", Relations: []string{"unit", "product", "month"}}, Selection: f.selection, Goal: goal, By: "tester", Limits: agent.Limits{Turns: 12}}
}

// qualify passes the capability test with the same channel.
func (f *taskFixture) qualify(t *testing.T) {
	t.Helper()
	x := f.input("capability", "")
	x.Selection, x.Proposal = "", f.proposal(t, "capability-preview").ID
	var a agent.Access
	f.task(t, &a, "capability", "-channel", f.channel, "-in", f.write(t, "capability.json", x), "-sample", "../../examples/p04-agents/capability/records.csv")
	if !a.SamplePassed.Passed || len(a.Steps) != 5 {
		t.Fatal(string(encodeTest(a)))
	}
}

func (f *taskFixture) create(t *testing.T, x taskInput) string {
	t.Helper()
	in := f.write(t, x.RequestID+".json", x)
	var shown struct {
		Created bool       `json:"created"`
		Copy    agent.Copy `json:"visible_copy"`
	}
	f.task(t, &shown, "create", "-channel", f.channel, "-in", in)
	if shown.Created || len(shown.Copy.SHA256) != 64 || shown.Copy.Level != "summary" {
		t.Fatal(string(encodeTest(shown)))
	}
	t.Logf("visible copy %s", encodeTest(shown))
	log, e := os.ReadFile(filepath.Join(f.work, "sessions", archived.Dir(), "activity.jsonl"))
	if bytes.Contains(log, []byte("result_shown")) || e != nil && !errors.Is(e, os.ErrNotExist) {
		t.Fatal("only the digest of the copy was shown, and a result was written down", e)
	}
	// Two processes send the same request.
	outs := f.both(t, "create", "-channel", f.channel, "-in", in, "-copy", shown.Copy.SHA256)
	var ids [2]taskCreated
	for i, raw := range outs {
		require(t, json.Unmarshal(raw, &ids[i]))
	}
	if ids[0] != ids[1] || ids[0].TaskID == "" {
		t.Fatal(ids)
	}
	return ids[0].TaskID
}
func (f *taskFixture) both(t *testing.T, args ...string) [2][]byte {
	t.Helper()
	var out, stderr [2]bytes.Buffer
	var cmds [2]*exec.Cmd
	for i := range cmds {
		cmds[i] = f.command(append([]string{"task"}, args...)...)
		cmds[i].Stdout, cmds[i].Stderr = &out[i], &stderr[i]
		require(t, cmds[i].Start())
	}
	for i, c := range cmds {
		if e := c.Wait(); e != nil {
			t.Fatal(e, stderr[i].String())
		}
	}
	return [2][]byte{out[0].Bytes(), out[1].Bytes()}
}

func TestTaskNormal(t *testing.T) {
	t.Parallel()
	f := taskSetup(t)
	x := f.input("normal", "核对产品月 08-2025-05 的规则。")
	refused := f.command("task", "create", "-channel", f.channel, "-in", f.write(t, "early.json", x), "-copy", strings.Repeat("0", 64))
	var stderr bytes.Buffer
	refused.Stderr = &stderr
	out, _ := refused.Output()
	if refused.ProcessState.ExitCode() != 2 || len(out) != 0 || !strings.Contains(stderr.String(), "sample_passed") {
		t.Fatalf("%s %s", out, stderr.String())
	}
	t.Logf("without the capability test: %s", stderr.String())
	f.qualify(t)

	id := f.create(t, x)
	r, e := agent.Open(f.runs, f.work)
	require(t, e)
	defer r.Close()
	name := func(turn int) string {
		job, e := r.CallJob(id, turn, "call-normal-"+string(rune('0'+turn)))
		require(t, e)
		return `"` + job + `"`
	}
	f.play(t, "model/normal.json", `"$base"`, `"`+f.base+`"`, `"$group"`, name(3), `"$group_run"`, name(5), `"$global"`, name(7))

	f.both(t, "run", "-task", id)
	var st agent.State
	f.task(t, &st, "run", "-task", id)
	if st.State != "waiting" || st.Waiting != "authorization" {
		t.Fatal(st)
	}
	// The researcher authorizes the previewed version. The task cannot.
	call, e := f.Jobs().Get(st.Job)
	require(t, e)
	status, e := f.ProposalStatus(call.Proposal)
	require(t, e)
	_, e = f.Authorize("tester", "", []branch.Item{{Proposal: call.Proposal, Version: status.Previews[len(status.Previews)-1]}}, 1)
	require(t, e)
	f.both(t, "run", "-task", id)
	f.task(t, &st, "run", "-task", id)
	if st.State != "completed" {
		t.Fatal(st)
	}
	var v agent.View
	f.task(t, &v, "show", "-task", id)
	if len(v.Turns) != 8 || v.Usage.Settled != 1032 || v.Usage.Held != 0 {
		t.Fatal(string(encodeTest(v)))
	}
	f.adopt(t, v)
	v = agent.View{}
	f.task(t, &v, "show", "-task", id)
	want := map[string]string{"plan": "present", "command": "present", "execution": "present", "artifacts": "present", "review": "missing", "adoption": "present"}
	for _, l := range v.Evidence {
		if l.State != want[l.Name] {
			t.Error(string(encodeTest(l)))
		}
	}
	t.Logf("task %s", encodeTest(v))
	kinds := map[string]int{}
	list, e := f.Jobs().Read(&jobs.Cursor{})
	require(t, e)
	for _, x := range list {
		if x.Type != "registered" {
			continue
		}
		j, e := f.Jobs().Get(x.JobID)
		require(t, e)
		if j.TaskID != id {
			continue
		}
		kinds[j.Kind]++
		t.Logf("job %s %s %s %s cost=%d %s", j.ID, j.Kind, j.Tool, j.Outcome, j.Cost, j.CostState)
	}
	if kinds["model_turn"] != 8 || kinds["tool_call"] != 7 || kinds["preview"] != 1 || kinds["run"] != 1 {
		t.Fatal(kinds)
	}
	for _, x := range v.Turns {
		t.Logf("egress %s", data(t, filepath.Join(f.work, "egress", x.Egress+".json")))
	}
	t.Logf("contrast sent %s", data(t, filepath.Join(f.work, "egress", v.Turns[5].Calls[0].Published, "content.json")))
	var all struct {
		Tasks []struct {
			Kind string `json:"kind"`
		} `json:"tasks"`
	}
	f.task(t, &all, "list")
	if len(all.Tasks) != 2 {
		t.Fatal(string(encodeTest(all)))
	}
	f.quiet(t)
}

func (f *taskFixture) adopt(t *testing.T, v agent.View) {
	t.Helper()
	c := v.Turns[4].Calls[0]
	j, e := f.Jobs().Get(c.RunJob)
	require(t, e)
	out, e := f.command("branch", "adopt", "-proposal", j.Proposal, "-run", c.Run, "-by", "tester").Output()
	require(t, e)
	t.Logf("adopted %s", out)
}

// quiet requires that no process of this command is left.
func (f *taskFixture) quiet(t *testing.T) {
	t.Helper()
	until(t, "processes of the task", func() bool {
		out, e := exec.Command("ps", "-axo", "command").Output()
		require(t, e)
		for line := range strings.Lines(string(out)) {
			if strings.Contains(line, f.work) && !strings.Contains(line, " serve ") {
				return false
			}
		}
		return true
	})
}

// left says whether a request may have been sent already. The core notes that before it
// sends, and until then a process that ends has sent nothing, so the next one starts over.
func (f *taskFixture) left(job string) bool {
	raw, e := os.ReadFile(filepath.Join(f.work, "jobs", job, "handoff.json"))
	return e == nil && strings.TrimSpace(string(raw)) == `"delivered"`
}

// A killed process leaves an unverified turn that nobody sends again.
func TestTaskKilled(t *testing.T) {
	t.Parallel()
	f := taskSetup(t)
	f.qualify(t)
	x := f.input("slow", "核对延迟。")
	id := f.create(t, x)
	raw := bytes.Replace(data(t, "../../examples/p04-agents/model/slow.json"), []byte("1500"), []byte("60000"), 1)
	require(t, os.WriteFile(f.script, raw, 0600))
	c := f.command("task", "run", "-task", id)
	require(t, c.Start())
	var v agent.View
	until(t, "the send", func() bool {
		f.task(t, &v, "show", "-task", id)
		return len(v.Turns) == 1 && f.left(v.Turns[0].JobID)
	})
	require(t, c.Process.Kill())
	c.Wait()
	for range 2 {
		var st agent.State
		f.task(t, &st, "run", "-task", id)
		if st.State != "unverified" || st.Job != v.Turns[0].JobID {
			t.Fatal(st)
		}
	}
	f.task(t, &v, "show", "-task", id)
	if len(v.Turns) != 1 || v.Usage.Unverified != 1 {
		t.Fatal(string(encodeTest(v)))
	}
	var in agent.Input
	f.task(t, &in, "input", "-task", id, "-request-id", "more", "-text", "请继续。")
	f.task(t, &v, "stop", "-task", id)
	if !v.Stopped || len(v.Inputs) != 2 || in.ID == "" {
		t.Fatal(string(encodeTest(v)))
	}
	f.quiet(t)
}

func TestTaskArguments(t *testing.T) {
	var out, stderr bytes.Buffer
	for _, args := range [][]string{{}, {"adopt"}, {"authorize"}, {"list"}, {"show", "-runs", "x", "-workspace", "y"}, {"list", "-runs", "x", "-workspace", "y", "more"},
		{"probe", "-runs", "x", "-workspace", "y", "-channel", "c", "-study", "t01"}, {"probe", "-runs", "x", "-workspace", "y", "-channel", "c", "-study", "t01", "-synthetic", "yes"}} {
		out.Reset()
		stderr.Reset()
		if code := taskCommand(args, &out, &stderr); code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), "usage: ") {
			t.Error(args, code, out.String(), stderr.String())
		}
	}
}
