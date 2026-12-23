package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func (f *fixture) capability(id, script string) Request {
	f.t.Helper()
	q := f.request(id, script)
	q.Sample = string(read(f.t, f.tmp+"/agents/capability/records.csv"))
	p, e := f.d.Propose(branch.Input{RequestID: "sample", Base: branch.Base{Run: f.base}, Scope: "batch", Changes: []branch.Change{{Lever: "dedupe", Old: "text", New: "all"}}, Label: "能力测试", Purpose: "能力测试", Reason: "能力测试", CreatedBy: "tester"})
	must(f.t, e)
	q.Proposal = p.ID
	return q
}
func passedItems(a Access) string {
	var out []string
	for _, x := range a.items() {
		if x.item.Passed {
			out = append(out, x.name)
		} else if x.item.Without == "" || x.item.Detail == "" {
			return "no explanation for " + x.name
		}
	}
	return strings.Join(out, " ")
}

func TestCapability(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.capability("sample", "capability/model_pass.json")
	// Each item needs its own evidence. A policy adds nothing else.
	a, e := f.Probe(context.Background(), q.Settings, refs.Study{ID: "t01", Synthetic: true})
	must(t, e)
	if passedItems(a) != "found handshake authenticated" {
		t.Fatal(passedItems(a))
	}
	task := f.request("formal", "capability/model_pass.json")
	if _, e := f.Create(task); !errors.Is(e, ErrAccess) || !strings.Contains(e.Error(), stepSample) || !strings.Contains(e.Error(), without[stepSample]) {
		t.Fatal(e)
	}
	f.permit("summary", actions, q.Settings)
	a, e = f.Probe(context.Background(), q.Settings, refs.Study{ID: "t01", Synthetic: true})
	must(t, e)
	if passedItems(a) != "found handshake authenticated authorized" {
		t.Fatal(passedItems(a))
	}
	if _, e := f.Create(task); !errors.Is(e, ErrAccess) {
		t.Fatal(e)
	}
	a, e = f.Capability(context.Background(), q)
	must(t, e)
	if passedItems(a) != "found handshake authenticated authorized sample_passed" || len(a.Steps) != 5 || f.sent() != 5 {
		t.Fatal(string(encode(a)))
	}
	for _, s := range a.Steps {
		if !s.Passed || s.Turn == "" || s.At == "" {
			t.Error(string(encode(s)))
		}
	}
	if got := string(read(t, f.work+"/tasks/"+a.Steps[0].Task+"/out/positive.txt")); got != "10\n" {
		t.Fatal(got)
	}
	// Nothing would heed a pause of a sample, so none is stored.
	sample := a.Steps[0].Task
	if e := f.Pause(sample); !errors.Is(e, ErrInvalid) || f.Paused(sample) {
		t.Fatal(e)
	}
	// The same request reads its saved steps.
	f.open()
	again, e := f.Capability(context.Background(), q)
	must(t, e)
	if f.sent() != 5 || !again.SamplePassed.Passed {
		t.Fatal(f.sent())
	}
	formal := f.start(task)
	if e := f.Pause(formal); e != nil || !f.Paused(formal) {
		t.Fatal(e)
	}
	// Another model is another identity and starts from nothing.
	other := f.request("other", "capability/model_pass.json")
	other.Settings.Model.Version = "2"
	if _, e := f.Create(other); !errors.Is(e, ErrAccess) || !strings.Contains(e.Error(), stepFound) {
		t.Fatal(e)
	}
}

// What was found out about a channel in a synthetic study is not taken for the
// real study with the same id.
func TestTwinAccess(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.capability("sample", "capability/model_pass.json")
	f.permit("summary", actions, q.Settings)
	_, e := f.Capability(t.Context(), q)
	must(t, e)
	const all, none = "found handshake authenticated authorized sample_passed", "found handshake authenticated"
	probe := func(synthetic bool, want string) {
		t.Helper()
		a, e := f.Probe(t.Context(), q.Settings, refs.Study{ID: "t01", Synthetic: synthetic})
		if must(t, e); passedItems(a) != want || a.Synthetic != jobs.KindOf(synthetic) {
			t.Fatal(string(encode(a)))
		}
	}
	probe(true, all)
	probe(false, none)
	// A record from before does not say which of the two it is about.
	probe(true, none+" authorized")
	a, e := f.Evidence(q.Settings)
	must(t, e)
	must(t, PassTrial(f.s, a.Channel, a.Executor, "job", "合成樣例"))
	probe(true, all)
	file := f.work + "/" + accessFile(a.Channel, a.Executor)
	old := bytes.Replace(read(t, file), []byte(`"synthetic":true,`), nil, 1)
	must(t, os.WriteFile(file, old, 0600))
	probe(true, none+" authorized")

	// The same holds for a channel that something else probes.
	keep := func(synthetic bool) bool {
		x, e := Keep(f.s, NewAccess("peer", refs.Study{ID: "t01", Synthetic: synthetic}, a.Executor))
		must(t, e)
		return x.SamplePassed.Passed
	}
	keep(true)
	must(t, PassTrial(f.s, "peer", a.Executor, "job", "合成樣例"))
	if !keep(true) || keep(false) {
		t.Fatal("a sample counts only in the study that it was passed in")
	}
}

func TestCapabilityFails(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.capability("sample", "capability/model_fail.json")
	f.permit("summary", actions, q.Settings)
	a, e := f.Capability(context.Background(), q)
	must(t, e)
	if a.SamplePassed.Passed || len(a.Steps) != 2 || !a.Steps[0].Passed || a.Steps[1].Passed || f.sent() != 2 || passedItems(a) != "found handshake authenticated authorized" {
		t.Fatal(string(encode(a)))
	}
	if _, e := f.Create(f.request("formal", "capability/model_fail.json")); !errors.Is(e, ErrAccess) {
		t.Fatal(e)
	}
}

// Each step is judged by files and receipts, not by the words of the reply.
func TestCapabilitySteps(t *testing.T) {
	t.Parallel()
	f := setup(t)
	call := func(name, args string) func(*model.Response) {
		return func(r *model.Response) {
			r.ToolCalls = []jobs.ToolCall{{ID: "changed", Name: name, Arguments: json.RawMessage(args)}}
		}
	}
	cases := []struct {
		step int
		edit func(*model.Response)
	}{
		{1, call("describe_run", `{}`)},
		{2, func(r *model.Response) {
			r.ToolCalls = []jobs.ToolCall{{ID: "extra", Name: "propose", Arguments: json.RawMessage(`{"scope":"batch","dedupe":"all"}`)}}
		}},
		{2, func(r *model.Response) {
			r.ToolCalls = []jobs.ToolCall{{ID: "extra", Name: "preview", Arguments: json.RawMessage(`{"sample":"capability"}`)}}
		}},
		{3, func(r *model.Response) {
			r.ToolCalls = append(r.ToolCalls, jobs.ToolCall{ID: "extra", Name: "propose", Arguments: json.RawMessage(`{"scope":"batch","dedupe":"all"}`)})
		}},
		{3, call("preview", `{"proposal":"PROPOSAL"}`)},
		{4, call("preview", `{"sample":"capability"}`)},
		{3, func(r *model.Response) { r.Text, r.ToolCalls = "已运行预览。", nil }},
		{4, call("note", `{"path":"out/positive.txt","content":"11\n"}`)},
		{4, call("note", `{"path":"out/other.txt","content":"10\n"}`)},
		{5, func(r *model.Response) { r.Text = `{"result":11}` }},
		{5, func(r *model.Response) { r.Model = "another" }},
	}
	q := f.capability("sample", "capability/model_pass.json")
	cases[4].edit = call("preview", `{"proposal":"`+q.Proposal+`"}`)
	var all []model.Settings
	for i := range cases {
		s := q.Settings
		s.ID = "channel-" + string(rune('a'+i))
		s.Model.Name = "fixture-" + s.ID
		all = append(all, s)
	}
	f.permit("summary", actions, all...)
	for i, c := range cases {
		q.RequestID, q.Settings = "sample-"+all[i].ID, all[i]
		f.edit = func(n int, r *model.Response) {
			if n == c.step {
				c.edit(r)
			}
		}
		a, e := f.Capability(context.Background(), q)
		must(t, e)
		if a.SamplePassed.Passed || len(a.Steps) != c.step || a.Steps[c.step-1].Passed {
			t.Error(i, string(encode(a)))
		}
		// Only the third step previews, and only what the researcher named.
		previews, proposals := 0, 0
		for _, x := range f.events("registered") {
			if j := f.job(x.JobID); j.TaskID == a.Steps[0].Task && j.Kind == "preview" {
				previews++
			}
		}
		list, e := f.d.Proposals()
		must(t, e)
		proposals = len(list)
		if want := map[bool]int{true: 1}[c.step > 3]; previews != want || proposals != 1 {
			t.Error(i, previews, proposals)
		}
	}
}

func TestCompute(t *testing.T) {
	raw := string(read(t, "../../examples/p04-agents/capability/records.csv"))
	var want struct {
		Units  []string `json:"units"`
		Result int      `json:"result"`
		SHA256 string   `json:"sha256"`
	}
	must(t, json.Unmarshal(read(t, "../../examples/p04-agents/capability/expected.json"), &want))
	got, e := compute(raw)
	if e != nil || !slices.Equal(got.units, want.Units) || got.result != want.Result || hash([]byte(got.file())) != want.SHA256 {
		t.Fatal(got, e)
	}
	for _, bad := range []string{"", "id,product\n1,2\n", "id,product,edited,label\n1,2,soon,1\n"} {
		if _, e := compute(bad); !errors.Is(e, ErrInvalid) {
			t.Error(bad, e)
		}
	}
}

func TestAccessIdentity(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.request("identity", "model/normal.json")
	f.permit("summary", actions, q.Settings)
	f.trust(q.Settings)
	x, e := f.executor(q.Settings)
	must(t, e)
	must(t, f.identify(Spec{Settings: q.Settings, Executor: x.Fingerprint()}, "another"))
	if e = f.s.ValidateIdentity(x.Fingerprint()); !errors.Is(e, errIdentity) {
		t.Fatal(e)
	}
	// A later matching name does not repair the identity. A new probe restarts.
	must(t, f.identify(Spec{Settings: q.Settings, Executor: x.Fingerprint()}, x.Model.Name))
	if e = f.s.ValidateIdentity(x.Fingerprint()); !errors.Is(e, errIdentity) {
		t.Fatal(e)
	}
	a, e := f.Probe(context.Background(), q.Settings, refs.Study{ID: "t01", Synthetic: true})
	must(t, e)
	if a.SamplePassed.Passed || a.Identity != nil || f.s.ValidateIdentity(x.Fingerprint()) != nil {
		t.Fatal(string(encode(a)))
	}
}
