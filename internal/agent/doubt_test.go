package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// earlier publishes a report on another run of the study to a channel, and removes
// whatever says that the study was the synthetic one. mend is what the researcher adds.
func (f *fixture) earlier(channel model.Settings, branch string, units ...string) (receipt string, mend func()) {
	t := f.t
	t.Helper()
	must(t, os.CopyFS(f.tmp+"/src", os.DirFS("../../examples/p02-three-maps")))
	line, code, e := baseline.Run(f.tmp+"/src/t01/"+branch+".manifest.json", f.runs)
	must(t, e)
	if code != 0 {
		t.Fatal(line)
	}
	run := strings.Fields(line)[1]
	c, e := f.Catalog(run, f.request("", "").Fields)
	must(t, e)
	x, e := f.executor(channel)
	must(t, e)
	a, e := Terms(f.s, refs.Study{ID: "t01", Synthetic: true}, channel.ID, x.Fingerprint(), "")
	must(t, e)
	r, e := c.Publish(f.s, "before", a, egress.Report{Run: run, Units: units})
	must(t, e)
	receipt = "egress/before.json"
	const said = `,"synthetic":true`
	ledger := f.work + "/egress/ledger/" + r.Recipient + ".jsonl"
	line = strings.TrimSuffix(string(read(t, ledger)), "\n")
	old := strings.Replace(line, said, "", 1)
	raw := strings.NewReplacer(said, "", r.LedgerSHA256, hash([]byte(old))).Replace(string(read(t, f.work+"/"+receipt)))
	request := f.work + "/egress/requests/before.json"
	if strings.Contains(line, "\n") || old == line || strings.Contains(raw, "synthetic") {
		t.Fatal(line, raw)
	}
	must(t, errors.Join(os.WriteFile(ledger, []byte(old+"\n"), 0600), os.WriteFile(f.work+"/"+receipt, []byte(raw), 0600),
		os.WriteFile(request, bytes.Replace(read(t, request), []byte(said), nil, 1), 0600)))
	return receipt, func() {
		must(t, os.WriteFile(f.work+"/"+receipt, []byte(strings.Replace(raw, `"study":"t01"`, `"study":"t01"`+said, 1)), 0600))
	}
}

// A call whose report depends on an earlier delivery that may be of the other study
// waits for the researcher. It is not refused, and nothing is asked twice.
func TestReportInDoubt(t *testing.T) {
	t.Parallel()
	const unit = "03-2025-03" // has one comment twice
	for _, x := range []struct {
		tool, args string
		branch     string
		units      []string
		held       bool // a risk holds the call up first
	}{{"describe_run", `{}`, "user", nil, false}, {"describe_unit", `{"unit":"` + unit + `"}`, "all", []string{unit}, false}, {"describe_run", `{}`, "user", nil, true}} {
		t.Run(x.tool+map[bool]string{true: " after a review"}[x.held], func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			q := f.request("doubt", "model/normal.json")
			peer := f.settings("two", "model/normal.json")
			peer.Model.Vendor = "other"
			f.permit("summary", append([]string{"resume_after_risk"}, actions...), q.Settings, peer)
			f.trust(q.Settings)
			if x.held {
				f.republish(func(p *policy.Policy) { p.Risks = []string{"read_summary"} })
			}
			f.edit = func(n int, r *model.Response) {
				if r.ToolCalls = nil; n == 1 {
					r.ToolCalls = []jobs.ToolCall{{ID: "look", Name: x.tool, Arguments: json.RawMessage(x.args)}}
				}
			}
			id := f.start(q)
			doubt := func(receipt string, e error) {
				t.Helper()
				if !errors.Is(e, jobs.ErrUnverified) || errors.Is(e, egress.ErrRestricted) || !strings.Contains(e.Error(), receipt) {
					t.Fatal(e)
				}
			}
			goes := func() error { _, e := f.Advance(t.Context(), id); return e }
			if x.held {
				st := f.advance(id, "waiting", "paused")
				checks := f.reviewed(st.Job, peer)
				goes = func() error { _, e := f.Approve(t.Context(), st.Job, checks, true, "已核对"); return e }
			}
			receipt, mend := f.earlier(q.Settings, x.branch, x.units...)
			sent := 0
			for i := range 2 {
				doubt(receipt, goes())
				if i == 0 {
					sent = f.sent()
				}
				f.open()
				if len(f.events("tool_blocked"))+len(f.events("turn_blocked")) != 0 {
					t.Fatal("refused")
				}
				for _, c := range f.show(id).Turns[0].Calls {
					if c.Outcome != "" {
						t.Fatal(string(encode(c)))
					}
				}
			}
			if f.sent() != sent {
				t.Fatal("asked again")
			}
			mend()
			must(t, goes())
			if x.held {
				f.advance(id, "waiting", "researcher_input")
			}
			c := f.show(id).Turns[0].Calls[0]
			if c.Outcome != "succeeded" || c.Reason != "" {
				t.Fatal(string(encode(c)))
			}
			if body := string(f.bodies[len(f.bodies)-1]); !strings.Contains(body, "抑制") {
				t.Error("the earlier delivery does not count", body)
			}
		})
	}
}

// Nor are the numbers of a handoff, that the next channel reads for the first time.
func TestHandoffInDoubt(t *testing.T) {
	t.Parallel()
	f := setup(t)
	a, b := f.request("first", "model/handoff_a.json"), f.request("second", "model/handoff_b.json")
	b.Settings = f.settings("two", "model/handoff_b.json")
	f.permit("summary", actions, a.Settings, b.Settings)
	f.trust(a.Settings, b.Settings)
	from := f.start(a)
	f.advance(from, "waiting", "researcher_input")
	id, e := f.Continue(from, b)
	must(t, e)
	receipt, mend := f.earlier(b.Settings, "user")
	n := f.sent()
	for range 2 {
		if _, e = f.Advance(t.Context(), id); !errors.Is(e, jobs.ErrUnverified) || errors.Is(e, egress.ErrRestricted) || !strings.Contains(e.Error(), receipt) {
			t.Fatal(e)
		}
		f.open()
	}
	reads := func() (out []string) {
		all, e := f.s.Jobs(id)
		must(t, e)
		for _, j := range all {
			if strings.HasPrefix(j.StepKey, "handoff-") {
				out = append(out, j.Outcome)
			}
		}
		return out
	}
	if f.sent() != n || len(reads()) != 0 {
		t.Fatal(f.sent(), reads())
	}
	mend()
	f.advance(id, "waiting", "authorization")
	if x := reads(); len(x) == 0 || slices.ContainsFunc(x, func(s string) bool { return s != "succeeded" }) {
		t.Fatal(x)
	}
}

// Content that somebody has to verify first is not refused either.
func TestTurnInDoubt(t *testing.T) {
	t.Parallel()
	f := setup(t)
	task := f.show(f.task("content", "model/normal.json")).Task
	doubt := error(&jobs.UnsaidError{Record: "egress/one.json", Study: "t01"})
	for _, x := range []struct {
		e     error
		state string
	}{{doubt, ""}, {egress.ErrRestricted, "blocked"}, {policy.ErrDenied, "blocked"}} {
		if st, e := f.refusedState(task, x.e); st.State != x.state || (e != nil) != (x.state == "") {
			t.Error(x.e, st, e)
		}
	}
	if n := len(f.events("turn_blocked")); n != 2 {
		t.Error(n)
	}
}

// What was composed for a task from before the kind of its study was recorded, and cut
// off then, is the content of the next attempt. It is no second delivery.
func TestEarlierContent(t *testing.T) {
	t.Parallel()
	f := setup(t)
	id := f.task("earlier", "model/normal.json")
	v := f.show(id)
	compose := func() (string, string) {
		t.Helper()
		m, inputs, e := f.next(v.Spec, v.Task, nil)
		must(t, e)
		request, e := f.turnName(v.Spec, 1)
		must(t, e)
		b, e := f.compose(v.Spec, v.Task, request, 0, m, inputs)
		must(t, e)
		a, e := f.access(v.Spec, v.Task)
		must(t, e)
		if a.Level != "summary" {
			t.Fatal(a)
		}
		links, e := json.Marshal(m.refs)
		must(t, e)
		// This is how it was named then.
		old := fmt.Sprintf(`[{"recipient":%q,"study":"t01","channel":%q,"level":"summary","policy_version":%d},%s]`, a.Recipient, a.Channel, a.PolicyVersion, links)
		return b.ContextID, fmt.Sprintf("ctx-%s-v%d-%s", request, a.PolicyVersion, Letters(old)[:16])
	}
	if got, old := compose(); got == old {
		t.Fatal("does not say the kind", got)
	}
	file := f.work + "/tasks/" + id + "/task.json"
	raw := read(t, file)
	early := bytes.Replace(raw, []byte(`"synthetic":true,`), nil, 1)
	if bytes.Equal(raw, early) {
		t.Fatal(string(raw))
	}
	must(t, os.WriteFile(file, early, 0600))
	if v = f.show(id); v.Task.Synthetic != jobs.Synthetic {
		t.Fatal(v.Task)
	}
	if got, old := compose(); got != old {
		t.Fatal(got, "was", old)
	}
}
