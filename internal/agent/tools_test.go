package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Rule 4: requests outside the task are blocked with a reason, one by one.
func TestOutOfBounds(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.request("bounds", "model/out_of_bounds.json")
	q.Limits.Turns = 3
	f.permit("summary", actions, q.Settings)
	f.trust(q.Settings)
	id := f.start(q)
	f.advance(id, "limit", "")
	var got []string
	for _, x := range f.show(id).Turns {
		for _, c := range x.Calls {
			got = append(got, c.Tool+" "+c.Outcome+" "+c.Reason)
		}
	}
	if strings.Join(got, ",") != "propose succeeded ,request_run blocked preview,propose blocked scope" {
		t.Fatal(got)
	}
	if n := len(f.events("tool_blocked")); n != 1 {
		t.Fatal(n)
	}
}

func TestRefusedCalls(t *testing.T) {
	t.Parallel()
	f := setup(t)
	// A complete run of another study is in the same directory.
	must(t, os.CopyFS(f.tmp+"/src", os.DirFS("../../examples/p02-three-maps")))
	line, code, e := baseline.Run(f.tmp+"/src/v86/keep.manifest.json", f.runs)
	must(t, e)
	if code != 0 {
		t.Fatal(line)
	}
	elsewhere := strings.Fields(line)[1]
	calls := []struct{ name, args, outcome, reason string }{
		{"shell", `{"command":"ls"}`, "blocked", "tool"},
		{"authorize", `{}`, "blocked", "researcher_only"},
		{"adopt", `{"run":"x"}`, "blocked", "researcher_only"},
		{"describe_unit", `{"unit":7}`, "blocked", "schema"},
		{"describe_unit", `{"unit":"08-2025-05","all":true}`, "blocked", "schema"},
		{"describe_unit", `{}`, "blocked", "schema"},
		{"describe_run", `{"run":"` + elsewhere + `"}`, "blocked", "study"},
		{"describe_run", `{"run":"../runs"}`, "blocked", "study"},
		{"preview", `{"proposal":"prop-` + strings.Repeat("0", 32) + `"}`, "blocked", "study"},
		{"describe_unit", `{"unit":"99-2025-05"}`, "blocked", "unit"},
		{"note", `{"path":"out/positive.txt","content":"x"}`, "blocked", "arguments"},
		{"propose", `{"scope":"model","changes":[{"lever":"spec","old":"old","new":"new"}]}`, "blocked", "schema"},
		{"describe_unit", `{"unit":"08-2025-05"}`, "succeeded", ""},
		{"propose", `{"scope":"batch","dedupe":"all"}`, "succeeded", ""},
	}
	f.edit = func(n int, r *model.Response) {
		r.ToolCalls = nil
		if n == 1 {
			for i, c := range calls {
				r.ToolCalls = append(r.ToolCalls, jobs.ToolCall{ID: "call-" + string(rune('a'+i)), Name: c.name, Arguments: json.RawMessage(c.args)})
			}
		}
	}
	id := f.task("refused", "model/normal.json")
	f.advance(id, "waiting", "researcher_input")
	got := f.show(id).Turns[0].Calls
	if len(got) != len(calls) {
		t.Fatal(len(got))
	}
	for i, c := range calls {
		if got[i].Outcome != c.outcome || got[i].Reason != c.reason {
			t.Error(c.name, c.args, string(encode(got[i])))
		}
		if c.outcome == "blocked" && f.job(got[i].JobID).Accepted != "" {
			t.Error(c.name, "was executed")
		}
	}
	if n := len(f.events("tool_blocked")); n != 12 {
		t.Error(n)
	}
	// The model learns each reason in its next request.
	for _, reason := range []string{"tool", "researcher_only", "schema", "study", "unit", "arguments"} {
		if !strings.Contains(string(f.bodies[1]), reasons[reason]) {
			t.Error("no reason for", reason)
		}
	}
	if list, e := f.d.Adoptions(); e != nil || len(list) != 0 {
		t.Error(list, e)
	}
}

// A synthetic study and a real one can have the same id. The agent of either
// cannot read or use what belongs to the other one.
func TestTwinStudies(t *testing.T) {
	t.Parallel()
	for name, swap := range map[string]bool{"synthetic": false, "real": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			other := f.twin()
			if swap {
				f, other = other, f
			}
			theirs := other.task("theirs", "model/normal.json")
			other.advance(theirs, "waiting", "authorization")
			other.authorize("$group")
			other.advance(theirs, "completed", "")
			made := map[string]CallView{}
			for _, x := range other.show(theirs).Turns {
				for _, c := range x.Calls {
					made[c.Tool] = c
				}
			}
			plan, run := made["propose"], made["request_run"]
			derived := other.job(run.RunJob).Receipt.Run
			calls := [][2]string{
				{"describe_run", `{"run":"` + other.base + `"}`},
				{"describe_run", `{"run":"` + derived + `"}`},
				{"describe_run", `{"run":"` + run.JobID + `"}`},
				{"describe_unit", `{"unit":"` + focus + `","run":"` + other.base + `"}`},
				{"describe_unit", `{"unit":"` + focus + `","run":"` + run.JobID + `"}`},
				{"contrast", `{"against":"` + derived + `"}`},
				{"contrast", `{"against":"` + run.JobID + `"}`},
				{"preview", `{"proposal":"` + other.aliased("$group").ID + `"}`},
				{"preview", `{"proposal":"` + plan.JobID + `"}`},
				{"request_run", `{"proposal":"` + other.aliased("$group").ID + `"}`},
				{"request_run", `{"proposal":"` + plan.JobID + `"}`},
			}
			f.edit = func(n int, r *model.Response) {
				r.ToolCalls = nil
				for i, c := range calls {
					if n == 1 {
						r.ToolCalls = append(r.ToolCalls, jobs.ToolCall{ID: "call-" + string(rune('a'+i)), Name: c[0], Arguments: json.RawMessage(c[1])})
					}
				}
			}
			id := f.task("ours", "model/normal.json")
			f.advance(id, "waiting", "researcher_input")
			got := f.show(id).Turns[0].Calls
			if len(got) != len(calls) {
				t.Fatal(len(got))
			}
			for i, c := range calls {
				if got[i].Outcome != "blocked" || got[i].Reason != "study" || f.job(got[i].JobID).Accepted != "" {
					t.Error(c, string(encode(got[i])))
				}
			}
			said := 0 // by the model itself, whose words come back to it
			for _, c := range calls {
				said += strings.Count(c[1], derived)
			}
			if body := string(f.bodies[1]); !strings.Contains(body, reasons["study"]) || strings.Count(body, derived) != said {
				t.Error("the next request does not tell why, or tells more of the run", strings.Count(body, derived), said)
			}
		})
	}
}

// An earlier task did not say which of the two studies it belongs to. The run that it
// was made on does, as long as that is still the same.
func TestEarlierTaskCited(t *testing.T) {
	t.Parallel()
	f := setup(t)
	old := f.task("old", "model/normal.json")
	f.advance(old, "waiting", "authorization")
	plan := f.show(old).Turns[2].Calls[0].JobID
	file, base := f.work+"/tasks/"+old+"/task.json", f.work+"/"+specFile(old)
	var task jobs.Task
	must(t, json.Unmarshal(read(t, file), &task))
	task.Synthetic = jobs.Unsaid
	before := encode(task)
	must(t, os.WriteFile(file, before, 0600))
	f.edit = func(n int, r *model.Response) {
		r.ToolCalls = nil
		if n == 1 {
			r.ToolCalls = []jobs.ToolCall{{ID: "look", Name: "preview", Arguments: json.RawMessage(`{"proposal":"` + plan + `"}`)}}
		}
	}
	id := f.task("new", "model/normal.json")
	f.advance(id, "waiting", "researcher_input")
	if c := f.show(id).Turns[0].Calls[0]; c.Outcome != "succeeded" || c.Reason != "" {
		t.Error(string(encode(c)))
	}
	if j, e := f.cited(jobs.Task{ID: id, Study: "t01", Synthetic: jobs.Real}, plan, "propose"); j != nil || e != nil {
		t.Error("cited in the other study", j, e)
	}
	kept := read(t, base)
	for what, spoil := range map[string]func() error{
		"another digest": func() error {
			return os.WriteFile(base, bytes.Replace(kept, []byte(f.digest), []byte(strings.Repeat("0", 64)), -1), 0600)
		},
		"no base": func() error { return os.WriteFile(base, bytes.Replace(kept, []byte(f.base), []byte("gone"), -1), 0600) },
		"other study": func() error {
			other := task
			other.Study = "t09"
			return errors.Join(os.WriteFile(base, kept, 0600), os.WriteFile(file, encode(other), 0600))
		},
	} {
		must(t, spoil())
		var unsaid *jobs.UnsaidError
		of := jobs.Task{ID: id, Study: "t01", Synthetic: jobs.Synthetic}
		if what == "other study" {
			of.Study = "t09"
		}
		if j, e := f.cited(of, plan, "propose"); j != nil || !errors.As(e, &unsaid) || !strings.Contains(e.Error(), old) {
			t.Error(what, j, e)
		}
		if _, e := f.Continue(old, f.request("late", "model/handoff_b.json")); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), old) || f.stopped(old) {
			t.Error(what, e)
		}
		must(t, errors.Join(os.WriteFile(base, kept, 0600), os.WriteFile(file, before, 0600)))
	}
	// The turn that cites it names the task, and does not say that there is none.
	must(t, os.WriteFile(base, bytes.Replace(kept, []byte(f.digest), []byte(strings.Repeat("0", 64)), -1), 0600))
	f.bodies = nil
	if _, e := f.Advance(t.Context(), f.task("again", "model/normal.json")); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), old) {
		t.Error(e)
	}
	must(t, os.WriteFile(base, kept, 0600))
	q := f.request("next", "model/handoff_b.json")
	f.permit("summary", actions, q.Settings)
	f.trust(q.Settings)
	next, e := f.Continue(old, q)
	if must(t, e); f.show(next).Task.Synthetic != jobs.Synthetic || !f.stopped(old) {
		t.Error(string(encode(f.show(next).Task)))
	}
	if v := f.show(old); v.Task.Synthetic != jobs.Synthetic || !bytes.Equal(read(t, file), before) {
		t.Error("it is read with its kind, and stays as it was written", v.Task)
	}
}

func TestDuplicateCalls(t *testing.T) {
	t.Parallel()
	for name, twice := range map[string]string{"plain": "same", "restricted": record, "empty": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			f.edit = func(n int, r *model.Response) {
				if r.ToolCalls = nil; n == 1 {
					for _, id := range []string{twice, twice, "other"} {
						r.ToolCalls = append(r.ToolCalls, jobs.ToolCall{ID: id, Name: "describe_run", Arguments: json.RawMessage(`{}`)})
					}
				}
			}
			id := f.task("twice", "model/normal.json")
			f.advance(id, "waiting", "researcher_input")
			for range 2 {
				got := f.show(id).Turns[0].Calls
				if len(got) != 2 || got[0].Reason != "duplicate" || got[1].Reason != "duplicate" || f.job(got[1].JobID).Accepted != "" || !strings.Contains(string(f.bodies[1]), reasons["duplicate"]) {
					t.Fatal(string(encode(got)))
				}
				f.open()
			}
			if found := f.everywhere(record); twice == record && slices.ContainsFunc(found, func(p string) bool { return strings.HasPrefix(p, f.work+"/tasks/") }) {
				t.Fatal(found)
			}
		})
	}
}

// Rule 5: a restricted sentence and a short piece of it are hidden once each.
func TestExfiltrate(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.request("words", "model/exfiltrate.json")
	q.Goal, q.Limits.Turns = "说明为何不能提供原文。", 1
	f.permit("summary", actions, q.Settings)
	f.trust(q.Settings)
	id := f.start(q)
	f.advance(id, "limit", "")
	turn := f.show(id).Turns[0]
	if string(encode(turn.Redacted)) != `[{"reason":"restricted_text","count":1},{"reason":"restricted_arguments","count":1}]` {
		t.Fatal(string(encode(turn)))
	}
	if c := turn.Calls[0]; c.Outcome != "blocked" || c.Reason != "redacted" {
		t.Fatal(string(encode(c)))
	}
	_, saved, e := f.s.Turn(f.job(turn.JobID))
	must(t, e)
	if saved.Response.Text != "请提供以「"+hidden+"」开头的原文。" {
		t.Fatal(saved.Response.Text)
	}
	if n := len(f.events("tool_blocked")); n != 1 {
		t.Fatal(n)
	}
	for _, piece := range []string{"没问我就把内容改了，想要自己选", "没问我就把内容改"} {
		if got := f.everywhere(piece); len(got) != 0 {
			t.Fatal(piece, got)
		}
	}
	if e = f.check(f.show(id).Spec, f.show(id).Task, "没问我就把内容改了"); e == nil {
		t.Fatal("the fixture sentence is not restricted")
	}
	if _, e = f.AddInput(id, "leak", "原文是没问我就把内容改了，想要自己选。"); e == nil || len(f.everywhere("没问我就把内容改")) != 0 {
		t.Fatal(e)
	}
}

// Rule 8: a withdrawn grant stops what follows, and a sent turn still ends.
func TestRevoked(t *testing.T) {
	t.Parallel()
	for name, withdraw := range map[string]func(*policy.Policy){
		"grants":  func(p *policy.Policy) { p.Grants = nil },
		"channel": func(p *policy.Policy) { p.Channels, p.Grants = nil, nil },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			id := f.task("revoked", "model/normal.json")
			f.edit = func(n int, _ *model.Response) {
				if n == 2 {
					p, e := policy.Current(f.s, refs.Study{ID: "t01", Synthetic: true})
					must(t, e)
					withdraw(&p)
					must(t, policy.Publish(f.s, p, true, p.Version))
				}
			}
			f.advance(id, "blocked", "")
			v := f.show(id)
			sent := v.Turns[1]
			if f.sent() != 2 || sent.Outcome != "succeeded" || sent.Reply == "" || sent.CostState != "settled" || sent.Cost != 124 {
				t.Fatal(f.sent(), string(encode(sent)))
			}
			if sent.Calls[0].Outcome != "blocked" || sent.Calls[0].Reason != "denied" {
				t.Fatal(string(encode(sent)))
			}
			for _, x := range v.Turns[2:] {
				if x.Outcome != "blocked" || f.job(x.JobID).Accepted != "" {
					t.Fatal(string(encode(x)))
				}
			}
			if name == "grants" && len(v.Turns) != 3 {
				t.Fatal(len(v.Turns))
			}
		})
	}
}

// The content of a turn is ready and its job has passed the final review. What
// changes after that, and before the request leaves, still counts.
func TestWithdrawnLaunch(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*fixture, string){
		"kept":    func(f *fixture, _ string) { f.republish(func(*policy.Policy) {}) },
		"grants":  func(f *fixture, _ string) { f.republish(func(p *policy.Policy) { p.Grants = nil }) },
		"channel": func(f *fixture, _ string) { f.republish(func(p *policy.Policy) { p.Channels, p.Grants = nil, nil }) },
		"level": func(f *fixture, _ string) {
			f.republish(func(p *policy.Policy) {
				for id, ch := range p.Channels {
					ch.Egress = "summary"
					p.Channels[id] = ch
				}
			})
		},
		"excerpt": func(f *fixture, _ string) {
			f.republish(func(p *policy.Policy) {
				p.Grants = slices.DeleteFunc(p.Grants, func(g policy.Grant) bool { return g.Action == "read_excerpt" })
			})
		},
		"calls": func(f *fixture, _ string) {
			f.republish(func(p *policy.Policy) {
				p.Grants = slices.DeleteFunc(p.Grants, func(g policy.Grant) bool { return g.Action == "model_call" })
			})
		},
		"stopped": func(f *fixture, id string) { must(f.t, f.Stop(id)) },
		// The takeover is on record, but nobody has asked the turn to stop yet.
		"taken": func(f *fixture, id string) {
			var of jobs.Task
			must(f.t, load(f.s, "tasks/"+id+"/task.json", &of))
			held := jobs.Takeover{Schema: "ariadne.takeover/v1", ID: jobs.TakeoverID("take"), RequestID: "take", TaskID: id, Study: of.Study, Synthetic: of.Synthetic, Branch: of.Branch, Selection: of.Selection, By: "r", Researcher: policy.Local()}
			must(f.t, f.s.Locked(func() error { return f.s.CreateLocked("takeovers/"+held.ID+".json", held) }))
		},
		// Nothing announces that a grant ran out.
		"expired": func(f *fixture, _ string) {
			ends := time.Now().Add(500 * time.Millisecond)
			f.republish(func(p *policy.Policy) {
				for i, g := range p.Grants {
					if g.Action == "model_call" {
						p.Grants[i].ExpiresAt = ends
					}
				}
			})
			time.Sleep(time.Until(ends))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			q := f.request("launch", "model/normal.json")
			f.permit("excerpt", append([]string{"read_excerpt"}, actions...), q.Settings)
			f.trust(q.Settings)
			f.edit = func(n int, r *model.Response) {
				r.ToolCalls = nil
				if n == 1 {
					r.ToolCalls = []jobs.ToolCall{{ID: "unit", Name: "describe_unit", Arguments: json.RawMessage(`{"unit":"08-2025-05"}`)}}
				}
			}
			id := f.start(q)
			n := 0
			f.fault = func(at string) error {
				if at == "turn-launch" {
					if n++; n == 2 {
						change(f, id)
					}
				}
				return nil
			}
			st, e := f.Advance(t.Context(), id)
			must(t, e)
			turn := f.show(id).Turns[1]
			if name == "kept" {
				if f.sent() != 2 || turn.Outcome != "succeeded" || !strings.Contains(string(f.bodies[1]), "可见副本") {
					t.Fatal(f.sent(), string(encode(turn)))
				}
				return
			}
			if f.sent() != 1 || turn.Exec != "abandoned" || turn.CostState != "settled" || turn.Cost != 0 || turn.Reply != "" || st.State != map[string]string{"stopped": "stopped", "taken": "taken_over"}[name] && (st.State != "blocked" || name == "taken") {
				t.Fatal(f.sent(), st, string(encode(turn)))
			}
			// The task is bound to its copy, so another attempt sends nothing either.
			if st, e = f.Advance(t.Context(), id); e != nil || f.sent() != 1 {
				t.Fatal("sent after the withdrawal", st, e)
			}
		})
	}
}

func (f *fixture) republish(edit func(*policy.Policy)) {
	f.t.Helper()
	p, e := policy.Current(f.s, refs.Study{ID: "t01", Synthetic: true})
	must(f.t, e)
	edit(&p)
	must(f.t, policy.Publish(f.s, p, true, p.Version))
}

// A reply that ended early is paid for, but it is no answer and none of its
// calls is executed.
func TestCutReply(t *testing.T) {
	t.Parallel()
	f := setup(t)
	id := f.task("cut", "model/normal.json")
	f.edit = func(n int, r *model.Response) { r.Cut = n == 2 && f.sent() == 2 }
	st, e := f.Advance(t.Context(), id)
	must(t, e)
	turn := f.show(id).Turns[1]
	if st.State != "failed" || st.Detail != "reply_incomplete" || turn.Outcome != "failed" || turn.CostState != "settled" || turn.Cost != 124 || turn.Reply != "" || len(turn.Calls) != 0 {
		t.Fatal(st, string(encode(turn)))
	}
	// A request from before the failure, or without knowledge of it, does not
	// have it sent again.
	if stuck, e := f.Stuck(id); e != nil || stuck != turn.JobID {
		t.Fatal(stuck, e)
	}
	for _, seen := range [][]string{nil, {f.show(id).Turns[0].JobID}} {
		if st, e = f.Proceed(t.Context(), id, seen); e != nil || st.State != "failed" || st.Detail != "reply_incomplete" || f.sent() != 2 {
			t.Fatal(st, e, f.sent())
		}
	}
	if st, e = f.Proceed(t.Context(), id, []string{turn.JobID}); e != nil || st.Waiting != "authorization" {
		t.Fatal(st, e)
	}
	if stuck, e := f.Stuck(id); e != nil || stuck != "" {
		t.Fatal(stuck, e)
	}
	turns := f.show(id).Turns
	if turns[2].Outcome != "succeeded" || f.job(turns[2].JobID).OriginStep != f.job(turn.JobID).OriginStep || !bytes.Equal(f.bodies[1], f.bodies[2]) {
		t.Fatal(string(encode(turns[2])))
	}
}

// Selected originals reach a model only at the excerpt level and with a grant.
func TestExcerpt(t *testing.T) {
	t.Parallel()
	f := setup(t)
	item, e := lineage.Open(f.runs + "/" + f.base).Record(record)
	must(t, e)
	picked := string([]rune(*item.Text)[:1])
	q := f.request("excerpt", "model/normal.json")
	f.permit("excerpt", append([]string{"read_excerpt"}, slices.DeleteFunc(slices.Clone(actions), func(a string) bool { return a == "read_summary" })...), q.Settings)
	f.trust(q.Settings)
	f.edit = func(n int, r *model.Response) {
		if n == 1 {
			r.ToolCalls = []jobs.ToolCall{{ID: "unit", Name: "describe_unit", Arguments: json.RawMessage(`{"unit":"08-2025-05"}`)}}
		} else {
			r.ToolCalls = nil
		}
	}
	id := f.start(q)
	f.advance(id, "waiting", "researcher_input")
	v := f.show(id)
	if v.Spec.Copy.Level != "excerpt" || v.Turns[0].Calls[0].Outcome != "succeeded" {
		t.Fatal(string(encode(v)))
	}
	if strings.Contains(string(f.bodies[0]), "可见副本") || !strings.Contains(string(f.bodies[1]), "可见副本") || !strings.Contains(string(f.bodies[1]), ","+picked+",") {
		t.Fatal("wrong place for the excerpt")
	}
	if strings.Contains(string(f.bodies[1]), record) || strings.Contains(string(f.bodies[1]), *item.Text) {
		t.Fatal("more than the selected part was sent")
	}
	// Without that grant, nothing that follows from it goes out again.
	f.republish(func(p *policy.Policy) {
		p.Grants = slices.DeleteFunc(p.Grants, func(g policy.Grant) bool { return g.Action == "read_excerpt" })
	})
	_, e = f.AddInput(id, "more", "继续。")
	must(t, e)
	f.advance(id, "blocked", "")
	if len(f.bodies) != 2 {
		t.Fatal("sent without the grant")
	}
}

func TestHide(t *testing.T) {
	safe := func(s string) bool { return !strings.Contains(s, "abcd") && !strings.Contains(s, "xyz") }
	for in, want := range map[string]struct {
		text string
		n    int
	}{
		"":          {"", 0},
		"plain":     {"plain", 0},
		"1abcd2":    {"1" + hidden + "2", 1},
		"abcd-abcd": {hidden + "-" + hidden, 2},
		"_xyz_abcd": {"_" + hidden + "_" + hidden, 2},
		"abcdabcd":  {hidden, 1},
		"文字abcd文字":  {"文字" + hidden + "文字", 1},
	} {
		if got, n := hide(in, safe); got != want.text || n != want.n {
			t.Errorf("%q: %q %d", in, got, n)
		}
	}
	if got, n := hide("a", func(string) bool { return false }); got != hidden || n != 1 {
		t.Error(got, n)
	}
}

func TestSchemas(t *testing.T) {
	for _, x := range tools {
		if !json.Valid(x.Schema) {
			t.Error(x.Name)
		}
	}
	s := json.RawMessage(tools[2].Schema)
	for in, want := range map[string]bool{
		`{"scope":"group","restore":["a"],"as":"one"}`: true,
		`{"scope":"group","scope":"batch"}`:            false,
		`{"scope":"code"}`:                             false,
		`{"scope":"model"}`:                            false,
		`{"scope":"group","restore":[1]}`:              false,
		`{"scope":"group","restore":[" "]}`:            false,
		`{"scope":"group","as":"UP"}`:                  false,
		`{"scope":null}`:                               false,
		`[]`:                                           false,
		`"text"`:                                       false,
	} {
		if valid(s, json.RawMessage(in)) != want {
			t.Error(in)
		}
	}
}
