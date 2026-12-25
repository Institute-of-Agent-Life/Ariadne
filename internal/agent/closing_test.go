package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func calls(name, args string) []jobs.ToolCall {
	return []jobs.ToolCall{{ID: "call-" + name, Name: name, Arguments: json.RawMessage(args)}}
}

// count lists the jobs of one kind that a task ever registered.
func (f *fixture) count(kind string) (n int) {
	f.t.Helper()
	for _, x := range f.events("registered") {
		if f.job(x.JobID).Kind == kind {
			n++
		}
	}
	return n
}

// Work that a risk holds up goes on as the same job once another model has
// reviewed it and the researcher has approved.
func TestRisk(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"model_call", "propose", "preview", "run_derived"} {
		for _, granted := range []bool{true, false} {
			if !granted && action != "propose" {
				continue
			}
			t.Run(action+map[bool]string{false: " without a grant"}[granted], func(t *testing.T) {
				t.Parallel()
				f := setup(t)
				q := f.request("risk", "model/normal.json")
				peer := f.settings("two", "model/normal.json")
				peer.Model.Vendor = "other"
				list := actions
				if granted {
					list = append([]string{"resume_after_risk"}, actions...)
				}
				f.permit("summary", list, q.Settings, peer)
				f.trust(q.Settings)
				f.republish(func(p *policy.Policy) { p.Risks = []string{action} })
				id := f.start(q)
				if action == "run_derived" {
					f.advance(id, "waiting", "authorization")
					f.authorize("$group")
				}
				st := f.advance(id, "waiting", "paused")
				held, sent := f.job(st.Job), f.sent()
				checks := f.reviewed(st.Job, peer)
				f.open()
				f.advance(id, "waiting", "paused")
				if f.sent() != sent {
					t.Fatal("sent while paused")
				}
				got, e := f.Approve(t.Context(), st.Job, checks, true, "已核对")
				if !granted {
					if j := f.job(st.Job); e == nil || j.Exec != "registered" || f.sent() != sent {
						t.Fatal(e, string(encode(j)))
					}
					return
				}
				must(t, e)
				if got.ID != held.ID || got.ContextSHA256 != held.ContextSHA256 || string(got.Args) != string(held.Args) || got.ArgumentsSHA256 != held.ArgumentsSHA256 {
					t.Fatal(string(encode(got)))
				}
				if _, e = f.Approve(t.Context(), st.Job, checks, true, "再次"); e == nil {
					t.Fatal("approved twice")
				}
				switch action {
				case "model_call":
					if f.sent() != sent+1 || got.Outcome != "succeeded" {
						t.Fatal(f.sent(), string(encode(got)))
					}
				case "propose":
					if list, e := f.d.Proposals(); e != nil || len(list) != 1 || got.Outcome != "succeeded" {
						t.Fatal(list, e, string(encode(got)))
					}
					f.advance(id, "waiting", "authorization")
				case "preview":
					// The preview itself waits for a decision of its own.
					if list := f.show(id).Turns[3].Calls; list[0].Outcome != "succeeded" || list[0].Reason != "waiting" {
						t.Fatal(string(encode(list)))
					}
					f.open()
					inner := f.advance(id, "waiting", "paused")
					if x := f.job(inner.Job); x.Kind != "preview" || x.Parent != st.Job || f.sent() != sent {
						t.Fatal(string(encode(x)))
					}
					checks = f.reviewed(inner.Job, peer)
					f.open()
					_, e = f.Approve(t.Context(), inner.Job, checks, true, "已核对")
					must(t, e)
					f.advance(id, "waiting", "authorization")
					if c := f.show(id).Turns[3].Calls[0]; c.Outcome != "succeeded" || c.Preview == 0 || f.count("preview") != 1 || f.sent() != 5 {
						t.Fatal(string(encode(c)), f.count("preview"), f.sent())
					}
				case "run_derived":
					f.advance(id, "completed", "")
					// The review came before the run. Nobody has reviewed its result.
					if got := states(f.show(id).Evidence); f.count("run") != 1 || got != "plan command execution artifacts" {
						t.Fatal(f.count("run"), got)
					}
				}
			})
		}
	}
}

// A capability turn without a known price goes on after the confirmation.
func TestCapabilityPrice(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.capability("sample", "capability/model_pass.json")
	f.permit("summary", actions, q.Settings)
	f.price("one", -1)
	var a Access
	for i := range 5 {
		_, e := f.Capability(t.Context(), q)
		if !errors.Is(e, jobs.ErrUnverified) || f.sent() != i {
			t.Fatal(i, f.sent(), e)
		}
		active, e := f.s.Active()
		must(t, e)
		j := active[slices.IndexFunc(active, func(j *jobs.Job) bool { return j.Waiting == "budget_confirm" })]
		must(t, budget.Confirm(f.s, j.ID, 1000, true))
		if i == 4 {
			a, e = f.Capability(t.Context(), q)
			must(t, e)
		}
	}
	if f.sent() != 5 || !a.SamplePassed.Passed {
		t.Fatal(f.sent(), string(encode(a)))
	}
}

// A grant that does not cover the run is a gap like a missing one. No run is
// registered before every gap is closed.
func TestRunGrants(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]func(*policy.Grant){
		"expired": func(g *policy.Grant) { g.ExpiresAt = time.Now().Add(-time.Hour) },
		"selection": func(g *policy.Grant) {
			g.Object.Selection, g.Object.SelectionSHA256 = "sel-"+strings.Repeat("0", 32), strings.Repeat("0", 64)
		},
		"scripts": func(g *policy.Grant) { g.Object.Scripts = g.Object.Scripts[1:] },
		"base":    func(g *policy.Grant) { g.Object.BaseRunSHA256 = strings.Repeat("0", 64) },
	} {
		for _, early := range []bool{true, false} {
			t.Run(name+map[bool]string{true: " authorized first"}[early], func(t *testing.T) {
				t.Parallel()
				f := setup(t)
				q := f.request("grants", "model/normal.json")
				f.permit("summary", actions, q.Settings)
				f.trust(q.Settings)
				var good []policy.Grant
				f.republish(func(p *policy.Policy) {
					good = slices.Clone(p.Grants)
					for i := range p.Grants {
						if p.Grants[i].Action == "run_derived" {
							spoil(&p.Grants[i])
						}
					}
				})
				f.edit = func(n int, _ *model.Response) {
					if n == 5 && early {
						f.authorize("$group")
					}
				}
				id := f.start(q)
				st := f.advance(id, "waiting", "authorization")
				want := []string{"authorization", "run_derived"}
				if early {
					want = want[1:]
				}
				if got := f.job(st.Job).Required; !slices.Equal(got, want) {
					t.Fatal(got)
				}
				if !early {
					f.authorize("$group")
				}
				f.open()
				f.advance(id, "waiting", "authorization")
				if f.count("run") != 0 {
					t.Fatal("registered a run")
				}
				f.republish(func(p *policy.Policy) { p.Grants = good })
				other, e := Open(f.runs, f.work)
				must(t, e)
				defer other.Close()
				other.Provider = f.provider
				done := make(chan error, 1)
				go func() { _, e := other.Advance(context.Background(), id); done <- e }()
				_, e = f.Advance(t.Context(), id)
				must(t, errors.Join(e, <-done))
				f.advance(id, "completed", "")
				if f.count("run") != 1 {
					t.Fatal(f.count("run"))
				}
			})
		}
	}
}

// A grant for one base does not open another base of the same study.
func TestOtherBase(t *testing.T) {
	t.Parallel()
	f := setup(t)
	line, code, e := baseline.Run(archive.dir+"/src/t01/all.manifest.json", f.runs)
	must(t, e)
	if code != 0 {
		t.Fatal(line)
	}
	other := strings.Fields(line)[1]
	v, e := baseline.OpenVerified(f.runs + "/" + other)
	must(t, e)
	digest := v.RunSHA256()
	v.Close()
	q := f.request("bases", "model/normal.json")
	f.permit("summary", actions, q.Settings)
	f.trust(q.Settings)
	f.edit = func(n int, r *model.Response) {
		if r.ToolCalls = nil; n == 1 {
			r.ToolCalls = append(append(calls("describe_run", `{"run":"`+other+`"}`), calls("describe_unit", `{"unit":"`+focus+`","run":"`+other+`"}`)...), calls("contrast", `{"against":"`+other+`"}`)...)
		}
	}
	id := f.start(q)
	f.advance(id, "waiting", "researcher_input")
	for i, reason := range []string{"denied", "denied", "arguments"} {
		if c := f.show(id).Turns[0].Calls[i]; c.Outcome != "blocked" || c.Reason != reason || c.Published != "" || f.job(c.JobID).Accepted != "" {
			t.Error(string(encode(c)))
		}
	}
	// What a grant names decides, not that the run is another one.
	view := f.show(id)
	for _, want := range []bool{false, true} {
		if ok, e := f.readable(view.Spec, view.Task, reading{"describe_run", other}); e != nil || ok != want {
			t.Fatal(ok, e)
		}
		f.republish(func(p *policy.Policy) {
			for _, g := range slices.Clone(p.Grants) {
				if g.Action == "read_summary" {
					g.ID, g.Object.BaseRunSHA256 = g.ID+"-other", digest
					p.Grants = append(p.Grants, g)
				}
			}
			slices.SortFunc(p.Grants, func(a, b policy.Grant) int { return strings.Compare(a.ID, b.ID) })
			p.Grants = slices.CompactFunc(p.Grants, func(a, b policy.Grant) bool { return a.ID == b.ID })
		})
	}
}

// The next channel gets no number that it may not read, and no original.
func TestHandoffReads(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		level string
		drop  string
		want  bool
	}{"excerpt": {"excerpt", "", true}, "no reading": {"summary", "read_summary", false}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			a, b := f.request("first", "model/handoff_a.json"), f.request("second", "model/handoff_b.json")
			b.Settings = f.settings("two", "model/handoff_b.json")
			f.permit(tc.level, append([]string{"read_excerpt"}, actions...), a.Settings, b.Settings)
			f.trust(a.Settings, b.Settings)
			from := f.start(a)
			f.advance(from, "waiting", "researcher_input")
			f.republish(func(p *policy.Policy) {
				p.Grants = slices.DeleteFunc(p.Grants, func(g policy.Grant) bool { return strings.HasPrefix(g.ID, "two-") && g.Action == tc.drop })
			})
			f.bodies = nil
			id, e := f.Continue(from, b)
			must(t, e)
			f.advance(id, "waiting", "authorization")
			body := string(f.bodies[0])
			if strings.Contains(body, "不能提供给你") == tc.want || strings.Contains(body, "coefficient") != tc.want || strings.Contains(body, `excerpt\\":[{`) || strings.Contains(body, `excerpt\":[{`) {
				t.Fatal(body)
			}
			files, e := os.ReadDir(f.work + "/egress")
			must(t, e)
			for _, x := range files {
				var got egress.Record
				if strings.HasPrefix(x.Name(), "pub-"+id+"-fact") && strings.HasSuffix(x.Name(), ".json") {
					if json.Unmarshal(read(t, f.work+"/egress/"+x.Name()), &got) != nil || got.Level != "summary" {
						t.Fatal(string(encode(got)))
					}
				}
			}
		})
	}
}

// A reply from another model counts, even if it cannot be billed.
func TestUnbilledModel(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.edit = func(_ int, r *model.Response) { r.RequestID, r.Model = "", "another" }
	id := f.task("unbilled", "model/normal.json")
	st := f.advance(id, "unverified", "")
	a, e := loadAccess(f.s, "one", f.show(id).Spec.Executor)
	must(t, e)
	if a.SamplePassed.Passed || a.Identity == nil || a.Identity.Executor.Model.Name != "unknown" || f.job(st.Job).Accepted != "" {
		t.Fatal(string(encode(a)))
	}
	if _, e = f.Create(f.request("next", "model/normal.json")); !errors.Is(e, ErrAccess) {
		t.Fatal(e)
	}
}

type probing struct {
	model.Provider
	during func()
}

func (p probing) Probe(ctx context.Context) (model.Probe, error) {
	p.during()
	return p.Provider.Probe(ctx)
}

// What a turn finds out while a probe runs is not written over.
func TestProbeDuringTurn(t *testing.T) {
	t.Parallel()
	for _, restart := range []bool{false, true} {
		f := setup(t)
		q := f.request("probe", "model/normal.json")
		f.permit("summary", actions, q.Settings)
		f.trust(q.Settings)
		x, e := f.executor(q.Settings)
		must(t, e)
		spec := Spec{Settings: q.Settings, Executor: x.Fingerprint()}
		if restart {
			must(t, f.identify(spec, "another"))
		}
		f.Provider = func(s model.Settings) (model.Provider, error) {
			p, e := model.Open(s)
			return probing{p, func() { must(t, f.identify(spec, "another")) }}, e
		}
		a, e := f.Probe(t.Context(), q.Settings, refs.Study{ID: "t01", Synthetic: true})
		must(t, e)
		if !a.Handshake.Passed || a.SamplePassed.Passed || !errors.Is(f.s.ValidateIdentity(spec.Executor), errIdentity) {
			t.Fatal(restart, string(encode(a)))
		}
	}
}

// Another installation is another identity, even while the first still exists.
func TestMovedProgram(t *testing.T) {
	t.Parallel()
	f := setup(t)
	id := f.task("moved", "model/normal.json")
	f.exe = f.tmp + "/moved"
	raw := read(t, os.Args[0])
	must(t, os.WriteFile(f.exe, raw, 0700))
	st := f.advance(id, "blocked", "")
	if f.sent() != 0 || !strings.Contains(st.Detail, errMoved.Error()) {
		t.Fatal(f.sent(), st)
	}
}

// Input is checked before any file holds it, also against the credential.
func TestInputKeptOut(t *testing.T) {
	t.Parallel()
	const key = "violet harbor lantern"
	f := setup(t)
	must(t, os.WriteFile(f.tmp+"/key", []byte(key), 0600))
	q := f.capability("sample", "")
	q.Settings = model.Settings{ID: "one", Provider: "openai", Endpoint: "http://127.0.0.1:9", Model: policy.Model{Vendor: "openai", Name: "fixture-one", Version: "1"}, MaxTokens: 500, Credential: model.Credential{File: f.tmp + "/key"}}
	f.permit("summary", actions, q.Settings)
	f.trust(q.Settings)
	task := q
	task.RequestID, task.Sample, task.Proposal = "formal", "", ""
	id := f.start(task)
	for name, try := range map[string]func(string) error{
		"goal": func(s string) error {
			x := task
			x.RequestID, x.Goal = "other", "請核對 "+s
			shown, e := f.Preview(x)
			if e == nil {
				x.Copy = shown.SHA256
				_, e = f.Create(x)
			}
			return e
		},
		"input": func(s string) error { _, e := f.AddInput(id, "more", "請核對 "+s); return e },
		"sample": func(s string) error {
			x := q
			x.Sample += "1," + s + ",008,2025-05-02,1\n"
			_, e := f.Capability(t.Context(), x)
			return e
		},
	} {
		for _, secret := range []string{key, "没问我就把内容改了"} {
			if e := try(secret); !errors.Is(e, egress.ErrRestricted) {
				t.Error(name, secret, e)
			}
			if got := f.everywhere(secret); len(got) != 0 {
				t.Error(name, got)
			}
		}
	}
}

// The name of a task is made of its request, and one in 256 ends in "sk". Such a
// task starts like any other, also with a goal that has words like this in it.
func TestNameLikeAKey(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.request("", "")
	q.Goal += " (risk-averse users)"
	f.permit("summary", actions, q.Settings)
	f.trust(q.Settings)
	for _, n := range []int{0, 58, 248} {
		q.RequestID = fmt.Sprintf("%032x", n)
		id := f.start(q)
		if strings.HasSuffix(id, "sk") != (n != 0) {
			t.Fatal("this request makes another name now", id)
		}
	}
}

// A handoff needs a still source, and a failed one leaves the source alone.
func TestHandoffStates(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(*fixture, string){
		"new":   func(*fixture, string) {},
		"words": func(f *fixture, id string) { f.advance(id, "waiting", "researcher_input") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			a, b := f.request("first", "model/normal.json"), f.request("second", "model/handoff_b.json")
			b.Settings = f.settings("two", "model/handoff_b.json")
			f.permit("summary", actions, a.Settings, b.Settings)
			f.trust(a.Settings, b.Settings)
			f.edit = func(_ int, r *model.Response) { r.Text, r.ToolCalls = "甲方的话。", nil }
			from := f.start(a)
			prepare(f, from)
			n := f.sent()
			id, e := f.Continue(from, b)
			must(t, e)
			f.advance(id, "waiting", "researcher_input")
			if f.sent() != n+1 || strings.Contains(string(f.bodies[n]), "甲方") || !f.show(from).Stopped {
				t.Fatal(f.sent())
			}
		})
	}
	t.Run("busy or taken", func(t *testing.T) {
		t.Parallel()
		f := setup(t)
		a, b := f.request("first", "model/normal.json"), f.request("second", "model/handoff_b.json")
		b.Settings = f.settings("two", "model/handoff_b.json")
		f.permit("summary", actions, a.Settings, b.Settings)
		f.trust(a.Settings, b.Settings)
		taken := f.request("taken", "model/handoff_b.json")
		taken.Settings = b.Settings
		f.start(taken)
		from := f.start(a)
		f.edit = func(n int, _ *model.Response) {
			if n == 2 {
				if _, e := f.Continue(from, b); !errors.Is(e, jobs.ErrConflict) {
					t.Error(e)
				}
			}
		}
		// The second turn is received, settled and followed by the third.
		f.advance(from, "waiting", "authorization")
		if v := f.show(from); f.sent() != 5 || v.Stopped || v.Usage.Held != 0 {
			t.Fatal(string(encode(v)))
		}
		// Between two jobs only the lease shows that someone is at work.
		release, ok, e := f.lease(from)
		if e != nil || !ok {
			t.Fatal(ok, e)
		}
		if _, e = f.Continue(from, b); !errors.Is(e, errBusy) || f.show(from).Stopped {
			t.Error(e)
		}
		release()
		taken.Goal = ""
		if _, e := f.Continue(from, taken); !errors.Is(e, jobs.ErrConflict) || f.show(from).Stopped {
			t.Fatal(e)
		}
	})
}

// Content that no job took does not stand in the way of the next attempt.
func TestDraft(t *testing.T) {
	t.Parallel()
	for name, wait := range map[string]string{"turn": "authorization", "answer": "researcher_input"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			if name == "answer" {
				f.edit = question
			}
			id := f.task("draft", "model/normal.json")
			if name == "answer" {
				f.advance(id, "waiting", wait)
				_, e := f.AddInput(id, "first", "第一条说明。")
				must(t, e)
			}
			v := f.show(id)
			hist, e := f.history(id)
			must(t, e)
			done := hist[:min(len(hist), 1)]
			m, inputs, e := f.next(v.Spec, v.Task, done)
			must(t, e)
			request, e := f.turnName(v.Spec, len(done)+1)
			must(t, e)
			_, e = f.compose(v.Spec, v.Task, request, len(done), m, inputs)
			must(t, e)
			_, e = f.AddInput(id, "second", "后来的说明。")
			must(t, e)
			f.open()
			f.advance(id, "waiting", wait)
			if got := strings.Count(string(f.bodies[len(done)]), "后来的说明"); got != 1 {
				t.Fatal(got)
			}
		})
	}
}

// The file of a call counts once the receipt names it.
func TestInterruptedCall(t *testing.T) {
	t.Parallel()
	for nth, tool := range map[int]string{1: "describe_run", 3: "propose", 4: "preview"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			id := f.task("calls", "model/normal.json")
			n, crash := 0, errors.New("crash")
			f.fault = func(at string) error {
				if at == "call-saved" {
					if n++; n == nth {
						return crash
					}
				}
				return nil
			}
			if _, e := f.Advance(t.Context(), id); !errors.Is(e, crash) {
				t.Fatal(e)
			}
			f.open()
			for range 2 {
				st := f.advance(id, "unverified", "")
				if j := f.job(st.Job); j.Tool != tool || f.sent() != nth {
					t.Fatal(string(encode(j)), f.sent())
				}
			}
			c := f.show(id).Turns[nth-1].Calls[0]
			if c.Reason != "unverified" || c.Published != "" || c.Proposal != "" {
				t.Fatal(string(encode(c)))
			}
			// The researcher gives it up. The model learns that nothing is known.
			must(t, f.s.Resolve(c.JobID, jobs.Resolution{Outcome: "abandoned", AcceptRisk: true, AcceptUnknownCost: true, Reason: "放棄"}))
			// Without its proposal the script has no more answers.
			if _, e := f.Advance(t.Context(), id); e != nil && !errors.Is(e, model.ErrScript) {
				t.Fatal(e)
			}
			if f.sent() <= nth || !strings.Contains(string(f.bodies[nth]), reasons["unverified"]) {
				t.Fatal(f.sent())
			}
		})
	}
}

// reviewed gives a paused job its independent review.
func (f *fixture) reviewed(job string, peer model.Settings) policy.Checks {
	t := f.t
	t.Helper()
	checks := policy.Checks{
		Identify: func(fp string) (policy.Executor, error) { return policy.Remeasure(f.s, fp, nil) },
		Snapshot: func(j *jobs.Job) (string, string, error) {
			for _, x := range []string{j.ArgumentsSHA256, j.ContentSHA256, j.ContextSHA256} {
				if x != "" {
					return x, f.digest, nil
				}
			}
			return "", "", nil
		},
	}
	if _, e := f.Approve(t.Context(), job, checks, true, "已核对"); e == nil {
		t.Fatal("approved without a review")
	}
	x, e := f.executor(peer)
	must(t, e)
	finish := func(j *jobs.Job) error {
		return errors.Join(f.s.Accept(j.ID, "review"), f.s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}), f.s.Settle(j.ID, "review", 0))
	}
	must(t, policy.Review(f.s, job, x.Fingerprint(), checks.Identify, func(b jobs.Binding) (*jobs.Job, error) { return f.s.ExecuteExternal(b, finish) }))
	risk, e := policy.RiskState(f.s, job)
	must(t, e)
	review := jobs.ID(risk.Review.RequestID)
	if f.job(review).Waiting == "paused" {
		// The review is a model turn too and waits for its own approval.
		_, e = policy.ResumeExternal(f.s, review, checks, true, "同意複核", finish)
		must(t, e)
	}
	must(t, policy.RecordReview(f.s, policy.ReviewResult{RiskID: job, ReviewID: review, Reviewer: x.Fingerprint(), Checkpoint: risk.Checkpoint, Inputs: risk.Inputs, Conclusion: policy.Agree, Reason: "一致"}))
	return checks
}

// While an approved call is carried out, nobody else moves the task.
func TestApproveAlone(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q, b := f.request("alone", "model/normal.json"), f.request("second", "model/handoff_b.json")
	peer := f.settings("two", "model/handoff_b.json")
	peer.Model.Vendor = "other"
	b.Settings = peer
	f.permit("summary", append([]string{"resume_after_risk"}, actions...), q.Settings, peer)
	f.trust(q.Settings, peer)
	f.republish(func(p *policy.Policy) { p.Risks = []string{"propose"} })
	id := f.start(q)
	st := f.advance(id, "waiting", "paused")
	checks := f.reviewed(st.Job, peer)
	other, e := Open(f.runs, f.work)
	must(t, e)
	defer other.Close()
	other.Provider = f.provider
	n, asked := f.sent(), 0
	f.fault = func(at string) error {
		if at == "call-saved" {
			asked++
			if got, e := other.Advance(t.Context(), id); e != nil || got.State != "running" {
				t.Error(got, e)
			}
			if _, e := other.Continue(id, b); !errors.Is(e, jobs.ErrConflict) {
				t.Error(e)
			}
		}
		return nil
	}
	_, e = f.Approve(t.Context(), st.Job, checks, true, "已核对")
	must(t, e)
	f.fault = nil
	if asked != 1 || f.sent() != n || f.show(id).Stopped {
		t.Fatal(asked, f.sent())
	}
	release, _, e := f.lease(id)
	must(t, e)
	if _, e = other.Approve(t.Context(), st.Job, checks, true, "再次"); !errors.Is(e, errAdvancing) {
		t.Error(e)
	}
	release()
	f.advance(id, "waiting", "authorization")
	if c := f.show(id).Turns[2].Calls[0]; c.Outcome != "succeeded" || c.Proposal == "" {
		t.Fatal(string(encode(c)))
	}
}

// Numbers that a request carries need the permission when it leaves, not only
// when it was written.
func TestWithdrawnNumbers(t *testing.T) {
	t.Parallel()
	for _, handed := range []bool{false, true} {
		for _, how := range []string{"launch", "expired", "price"} {
			t.Run(how+map[bool]string{true: " after a handoff"}[handed], func(t *testing.T) {
				t.Parallel()
				f := setup(t)
				q, b := f.request("numbers", "model/handoff_a.json"), f.request("second", "model/handoff_b.json")
				b.Settings = f.settings("two", "model/handoff_b.json")
				f.permit("summary", actions, q.Settings, b.Settings)
				f.trust(q.Settings, b.Settings)
				f.edit = func(n int, r *model.Response) {
					if r.ToolCalls = nil; n == 1 && !strings.Contains(string(f.bodies[len(f.bodies)-1]), "交接") {
						r.ToolCalls = calls("describe_unit", `{"unit":"`+focus+`"}`)
					}
				}
				id, channel, turn := f.start(q), "one", 2
				withdraw := func() {
					until := time.Now().Add(400 * time.Millisecond)
					f.republish(func(p *policy.Policy) {
						if how != "expired" {
							p.Grants = slices.DeleteFunc(p.Grants, func(g policy.Grant) bool { return g.Action == "read_summary" })
						}
						for i, g := range p.Grants {
							if g.Action == "read_summary" {
								p.Grants[i].ExpiresAt = until
							}
						}
					})
					if how == "expired" {
						time.Sleep(time.Until(until))
					}
				}
				if handed {
					f.advance(id, "waiting", "researcher_input")
					var e error
					id, e = f.Continue(id, b)
					must(t, e)
					channel, turn = "two", 1
				}
				n := f.sent()
				if how == "price" {
					if !handed {
						f.fault = func(at string) error {
							if at == "call-saved" {
								f.price(channel, -1)
							}
							return nil
						}
					} else {
						f.price(channel, -1)
					}
					st := f.advance(id, "waiting", "budget_confirm")
					withdraw()
					// A withdrawal ends the work that waits, or the last check does.
					budget.Confirm(f.s, st.Job, 1000, true)
				} else {
					launches := 0
					f.fault = func(at string) error {
						if at == "turn-launch" {
							if launches++; launches == turn {
								withdraw()
							}
						}
						return nil
					}
				}
				before := f.sent()
				_, e := f.Advance(t.Context(), id)
				must(t, e)
				f.fault = nil
				if handed || how == "price" {
					n = before
				} else {
					n++
				}
				x := f.show(id).Turns[turn-1]
				if j := f.job(x.JobID); !j.NeverRan() && j.Outcome != "abandoned" || j.Cost != 0 || f.show(id).Usage.Held != 0 {
					t.Fatal(string(encode(x)))
				}
				for i, body := range f.bodies {
					if i >= n && strings.Contains(string(body), "coefficient") {
						t.Fatal("sent after the withdrawal", i, n)
					}
				}
				if how == "price" {
					return
				}
				// The next attempt goes on without the numbers and says so.
				_, e = f.Advance(t.Context(), id)
				must(t, e)
				if last := string(f.bodies[len(f.bodies)-1]); f.sent() == n || strings.Contains(last, "coefficient") || !strings.Contains(last, "不能提供给你") {
					t.Fatal(f.sent(), n, last)
				}
			})
		}
	}
}

// Results that are gone or changed are not used and nothing depends on them.
func TestDamagedResult(t *testing.T) {
	t.Parallel()
	for name, damage := range map[string]func(string) error{
		"gone": os.Remove,
		"changed": func(p string) error {
			raw, e := os.ReadFile(p)
			return errors.Join(e, os.WriteFile(p, append(raw, ' '), 0600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			b := f.request("second", "model/handoff_b.json")
			b.Settings = f.settings("two", "model/handoff_b.json")
			q := f.request("damaged", "model/normal.json")
			f.permit("summary", actions, q.Settings, b.Settings)
			f.trust(q.Settings, b.Settings)
			id := f.start(q)
			f.advance(id, "waiting", "authorization")
			f.authorize("$group")
			f.advance(id, "completed", "")
			c := f.show(id).Turns[5].Calls[0]
			if c.Tool != "contrast" || c.Report == nil {
				t.Fatal(string(encode(c)))
			}
			must(t, damage(f.work+"/"+resultFile(id, c.JobID)))
			_, e := f.AddInput(id, "more", "继续。")
			must(t, e)
			f.unusable(id, b)
		})
	}
	// A blocked call has no digest, so its file can only say that it was blocked.
	for name, edit := range map[string]func(*Result){
		"success without a report": func(x *Result) { *x = Result{Outcome: "succeeded", Published: "x"} },
		"success":                  func(x *Result) { x.Outcome = "succeeded" },
		"another outcome":          func(x *Result) { x.Outcome = "failed" },
		"numbers":                  func(x *Result) { x.Published = "x" },
		"other job":                func(x *Result) { x.JobID = jobs.ID("other") },
		"other tool":               func(x *Result) { x.Tool = "note" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			b := f.request("second", "model/handoff_b.json")
			b.Settings = f.settings("two", "model/handoff_b.json")
			q := f.request("damaged", "model/normal.json")
			f.permit("summary", actions, q.Settings, b.Settings)
			f.trust(q.Settings, b.Settings)
			f.edit = func(n int, r *model.Response) {
				if r.ToolCalls = nil; n == 1 {
					r.ToolCalls = calls("describe_unit", `{"unit":"none"}`)
				}
			}
			id := f.start(q)
			f.advance(id, "waiting", "researcher_input")
			c := f.show(id).Turns[0].Calls[0]
			if c.Outcome != "blocked" || c.Reason == "" {
				t.Fatal(string(encode(c)))
			}
			file := f.work + "/" + resultFile(id, c.JobID)
			var x Result
			must(t, json.Unmarshal(read(t, file), &x))
			edit(&x)
			must(t, os.WriteFile(file, encode(x), 0600))
			_, e := f.AddInput(id, "more", "继续。")
			must(t, e)
			f.unusable(id, b)
		})
	}
}

// unusable expects that a task cannot be shown, moved or handed on.
func (f *fixture) unusable(id string, next Request) {
	f.t.Helper()
	n := f.sent()
	if _, e := f.Show(id); !errors.Is(e, jobs.ErrUnverified) {
		f.t.Error("shown", e)
	}
	if _, e := f.Advance(f.t.Context(), id); !errors.Is(e, jobs.ErrUnverified) {
		f.t.Error("moved", e)
	}
	if _, e := f.Continue(id, next); !errors.Is(e, jobs.ErrUnverified) || f.stopped(id) || f.sent() != n {
		f.t.Error("handed on", e)
	}
}

// A run that goes on by itself is not ended by a repeated handoff.
func TestHandoffWhileRunning(t *testing.T) {
	t.Parallel()
	f := setup(t)
	a, b := f.request("first", "model/normal.json"), f.request("second", "model/handoff_b.json")
	b.Settings = f.settings("two", "model/handoff_b.json")
	f.permit("summary", actions, a.Settings, b.Settings)
	f.trust(a.Settings, b.Settings)
	from := f.start(a)
	f.advance(from, "waiting", "authorization")
	id, e := f.Continue(from, b)
	must(t, e)
	must(t, os.Remove(f.work+"/"+handedFile(id)))
	must(t, os.Remove(f.work+"/"+stopFile(from)))
	f.authorize("$group")
	other, e := Open(f.runs, f.work)
	must(t, e)
	defer other.Close()
	other.Provider = f.provider
	done := make(chan error, 1)
	go func() { _, e := other.Advance(t.Context(), from); done <- e }()
	var run *jobs.Job
	for end := time.Now().Add(20 * time.Second); run == nil; time.Sleep(5 * time.Millisecond) {
		active, e := f.s.Active()
		must(t, e)
		for _, j := range active {
			if j.Kind == "run" && j.Exec == "started" && f.s.Control(j.ID, "pause") == nil {
				run = j
			}
		}
		if time.Now().After(end) {
			t.Fatal("no run to pause")
		}
	}
	// The process that moved the task is gone, and its lease with it.
	must(t, os.Remove(f.work+"/tasks/"+from+"/advance.lock"))
	if _, e = f.Continue(from, b); !errors.Is(e, errBusy) || f.stopped(from) || f.job(run.ID).StopRequested {
		t.Error(e)
	}
	must(t, f.s.Control(run.ID, "resume"))
	must(t, <-done)
	if j := f.job(run.ID); j.Outcome != "succeeded" {
		t.Fatal(string(encode(j)))
	}
}

// Handed numbers are new to the next channel, so its grant counts them once.
func TestHandoffCount(t *testing.T) {
	t.Parallel()
	for _, left := range []int{0, 1} {
		t.Run(string(rune('0'+left)), func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			a, b := f.request("first", "model/normal.json"), f.request("second", "model/handoff_b.json")
			b.Settings = f.settings("two", "model/handoff_b.json")
			f.permit("summary", actions, a.Settings, b.Settings)
			f.trust(a.Settings, b.Settings)
			f.republish(func(p *policy.Policy) {
				for i, g := range p.Grants {
					if strings.HasPrefix(g.ID, "two-") && g.Action == "read_summary" {
						p.Grants[i].Limits.Count = left + 1
					}
				}
			})
			unit := calls("describe_unit", `{"unit":"`+focus+`"}`)
			f.edit = func(n int, r *model.Response) {
				if r.ToolCalls = nil; n == 1 {
					r.ToolCalls = unit
				}
			}
			// The channel uses one reading in a task of its own.
			q := f.request("other", "model/handoff_b.json")
			q.Settings, q.Goal = b.Settings, goal+" preview, run"
			f.advance(f.start(q), "waiting", "researcher_input")
			from := f.start(a)
			f.advance(from, "waiting", "researcher_input")
			id, e := f.Continue(from, b)
			must(t, e)
			n := f.sent()
			f.advance(id, "waiting", "researcher_input")
			first, next := string(f.bodies[n]), string(f.bodies[n+1])
			for _, body := range []string{first, next} {
				if strings.Contains(body, "coefficient") != (left == 1) || strings.Contains(body, "不能提供给你") == (left == 1) {
					t.Fatal(body)
				}
			}
			if c := f.show(id).Turns[0].Calls[0]; c.Outcome != "blocked" {
				t.Fatal("more than the grant allows", string(encode(c)))
			}
		})
	}
}

// drift replaces the base by one whose script changes more than it was asked.
func (f *fixture) drift() {
	t := f.t
	t.Helper()
	src := f.tmp + "/src"
	must(t, os.CopyFS(src, os.DirFS(archive.dir+"/src")))
	script := src + "/t01/scripts/clean.py"
	old := `    write("out/membership.csv", header, members)`
	text := string(read(t, script))
	if strings.Count(text, old) != 1 {
		t.Fatal("other script")
	}
	text = strings.Replace(text, old, "    if args.restore: members[0][4] = 'drift'\n"+old, 1)
	must(t, os.WriteFile(script, []byte(text), 0600))
	file := src + "/t01/base.manifest.json"
	was := hash(read(t, archive.dir+"/src/t01/scripts/clean.py"))
	manifest := string(read(t, file))
	if !strings.Contains(manifest, was) {
		t.Fatal("other manifest")
	}
	must(t, os.WriteFile(file, []byte(strings.ReplaceAll(manifest, was, hash([]byte(text)))), 0600))
	var m map[string]any
	must(t, json.Unmarshal(read(t, file), &m))
	digest, e := baseline.Digest(file)
	must(t, e)
	m["confirmation"].(map[string]any)["digest"] = digest
	must(t, os.WriteFile(file, encode(m), 0600))
	line, code, e := baseline.Run(file, f.runs)
	if e != nil || code != 0 {
		t.Fatal(line, e)
	}
	f.base = strings.Fields(line)[1]
	v, e := baseline.OpenVerified(f.runs + "/" + f.base)
	must(t, e)
	f.digest = v.RunSHA256()
	v.Close()
	f.choose()
	f.open()
}

// A preview that had to wait counts as what it turned out to be.
func TestLatePreview(t *testing.T) {
	t.Parallel()
	for how, want := range map[string]string{"scope": "failed/scope", "refused": "blocked/denied", "resolved": "/unverified"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			if how == "scope" {
				f.drift()
			}
			q, b := f.request("late", "model/normal.json"), f.request("second", "model/handoff_b.json")
			peer := f.settings("two", "model/handoff_b.json")
			peer.Model.Vendor = "other"
			b.Settings = peer
			f.permit("summary", append([]string{"resume_after_risk"}, actions...), q.Settings, peer)
			f.trust(q.Settings, peer)
			f.republish(func(p *policy.Policy) { p.Risks = []string{"preview"} })
			f.edit = func(n int, r *model.Response) {
				if n > 4 {
					r.ToolCalls = nil
				}
			}
			id := f.start(q)
			st := f.advance(id, "waiting", "paused")
			_, e := f.Approve(t.Context(), st.Job, f.reviewed(st.Job, peer), true, "已核对")
			must(t, e)
			inner := f.advance(id, "waiting", "paused")
			checks := f.reviewed(inner.Job, peer)
			if how == "refused" {
				f.republish(func(p *policy.Policy) {
					p.Grants = slices.DeleteFunc(p.Grants, func(g policy.Grant) bool { return strings.HasPrefix(g.ID, "one-") && g.Action == "preview" })
				})
			}
			_, e = f.Approve(t.Context(), inner.Job, checks, true, "已核对")
			if how != "refused" {
				must(t, e)
			}
			if how == "resolved" {
				j := f.job(inner.Job)
				j.Resolution = &jobs.Resolution{Outcome: "succeeded", Reason: "合成"}
				j.Receipt = nil
				must(t, os.WriteFile(f.work+"/jobs/"+j.ID+"/job.json", encode(j), 0600))
				hist, e := f.history(id)
				must(t, e)
				res, e := f.result(hist[3].calls[0].job)
				if got := res.Outcome + "/" + res.Reason; e != nil || got != want {
					t.Fatal(got, e)
				}
				return
			}
			f.edit = question
			if _, e = f.Advance(t.Context(), id); e != nil {
				t.Fatal(e)
			}
			if c := f.show(id).Turns[3].Calls[0]; c.Outcome+"/"+c.Reason != want {
				t.Fatal(string(encode(c)))
			}
			next, e := f.Continue(id, b)
			must(t, e)
			h, e := f.handoff(next)
			must(t, e)
			if slices.ContainsFunc(h.Facts, func(x Fact) bool { return x.Kind == "preview" }) || !slices.Contains(h.Gaps, "preview") {
				t.Fatal(string(encode(h)))
			}
		})
	}
}

// An interrupted capability test does not carry out what a later step refuses.
func TestCapabilityCut(t *testing.T) {
	t.Parallel()
	for name, args := range map[string]string{"propose": `{"scope":"batch","dedupe":"all"}`, "preview": `{"sample":"capability"}`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			q := f.capability("sample", "capability/model_pass.json")
			f.permit("summary", actions, q.Settings)
			f.edit = func(n int, r *model.Response) {
				if n == 2 {
					r.ToolCalls = calls(name, args)
				}
			}
			replies := 0
			f.fault = func(at string) error {
				if at == "turn-received" {
					if replies++; replies == 2 {
						return os.ErrDeadlineExceeded
					}
				}
				return nil
			}
			if _, e := f.Capability(t.Context(), q); e == nil {
				t.Fatal("not interrupted")
			}
			f.fault = nil
			f.open()
			a, e := f.Capability(t.Context(), q)
			must(t, e)
			list, e := f.d.Proposals()
			must(t, e)
			if len(a.Steps) != 2 || a.Steps[1].Passed || len(list) != 1 || f.count("preview") != 0 || f.sent() != 2 {
				t.Fatal(string(encode(a)), len(list), f.count("preview"), f.sent())
			}
			if c := f.show(a.Steps[1].Task).Turns[1].Calls[0]; c.Outcome != "blocked" || c.Reason != "step" {
				t.Fatal(string(encode(c)))
			}
		})
	}
}

// A cut-off handoff leaves one task that can go on, never two.
func TestHandoffCut(t *testing.T) {
	t.Parallel()
	for _, moved := range []bool{false, true} {
		for _, stored := range []bool{false, true} {
			t.Run(map[bool]string{true: "moved"}[moved]+map[bool]string{true: " stored"}[stored], func(t *testing.T) {
				t.Parallel()
				f := setup(t)
				a, b := f.request("first", "model/normal.json"), f.request("second", "model/handoff_b.json")
				b.Settings = f.settings("two", "model/handoff_b.json")
				f.permit("summary", actions, a.Settings, b.Settings)
				f.trust(a.Settings, b.Settings)
				f.edit = question
				from := f.start(a)
				f.advance(from, "waiting", "researcher_input")
				id, e := f.Continue(from, b)
				must(t, e)
				// The process died before the source was ended.
				must(t, os.Remove(f.work+"/"+handedFile(id)))
				must(t, os.Remove(f.work+"/"+stopFile(from)))
				if !stored {
					must(t, os.Remove(f.work+"/"+specFile(id)))
				}
				f.open()
				n := f.sent()
				if stored {
					f.advance(id, "blocked", "")
					// It cannot hand on either what it has not taken over.
					c := f.request("third", "model/handoff_b.json")
					c.Settings = b.Settings
					if _, e = f.Continue(id, c); !errors.Is(e, jobs.ErrConflict) || f.stopped(id) || f.stopped(from) || f.sent() != n {
						t.Fatal(e)
					}
				}
				if moved {
					_, e = f.AddInput(from, "more", "继续。")
					must(t, e)
					f.edit = func(_ int, r *model.Response) {
						r.ToolCalls = calls("note", `{"kind":"disagreement","text":"口径不同。"}`)
					}
					q := f.show(from).Spec
					q.Limits.Turns = 2
					must(t, f.s.Locked(func() error { return f.s.SaveLocked(specFile(from), q) }))
					if _, e = f.Advance(t.Context(), from); e != nil {
						t.Fatal(e)
					}
				}
				f.edit = nil
				if moved {
					if _, e = f.Continue(from, b); !errors.Is(e, jobs.ErrConflict) || f.stopped(from) {
						t.Fatal(e)
					}
				}
				// The researcher can also end the source by hand.
				if moved || stored {
					must(t, f.Stop(from))
				}
				if stored {
					f.advance(id, "blocked", "")
				}
				_, e = f.Continue(from, b)
				if moved {
					if !errors.Is(e, jobs.ErrConflict) {
						t.Fatal(e)
					}
					return
				}
				must(t, e)
				if !f.stopped(from) || f.sent() != n {
					t.Fatal("source goes on")
				}
				f.advance(from, "stopped", "")
			})
		}
	}
}

// One run that is left in a grant is enough for one run, in either order.
func TestLastRun(t *testing.T) {
	t.Parallel()
	for _, early := range []bool{true, false} {
		t.Run(map[bool]string{true: "early", false: "late"}[early], func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			q := f.request("last", "model/normal.json")
			f.permit("summary", actions, q.Settings)
			f.trust(q.Settings)
			f.republish(func(p *policy.Policy) {
				p.Grants = slices.DeleteFunc(p.Grants, func(g policy.Grant) bool { return g.ID == "one-wide-run_derived" })
				for i, g := range p.Grants {
					if g.Action == "run_derived" {
						p.Grants[i].Limits.Count = 1
					}
				}
			})
			f.edit = func(n int, _ *model.Response) {
				if n == 5 && early {
					f.authorize("$group")
				}
			}
			id := f.start(q)
			if !early {
				f.advance(id, "waiting", "authorization")
				f.authorize("$group")
			}
			f.advance(id, "completed", "")
			c := f.show(id).Turns[4].Calls[0]
			if f.count("run") != 1 || c.Outcome != "blocked" || early && c.Reason != "ready" {
				t.Fatal(f.count("run"), string(encode(c)))
			}
			// Nothing is left for another task.
			f.edit = func(n int, r *model.Response) {
				if r.ToolCalls = nil; n == 1 {
					r.ToolCalls = calls("request_run", `{"proposal":"`+jobs.ID(f.aliased("$group").RequestID)+`"}`)
				}
			}
			q.RequestID = "another"
			next := f.start(q)
			if _, e := f.Advance(t.Context(), next); e != nil {
				t.Fatal(e)
			}
			if f.count("run") != 1 {
				t.Fatal("ran without a grant")
			}
		})
	}
}

// Later evidence about a channel does not vouch for an earlier reply.
func TestCapabilityReplay(t *testing.T) {
	t.Parallel()
	f := setup(t)
	first := f.capability("first", "capability/model_pass.json")
	f.permit("summary", actions, first.Settings)
	f.edit = func(n int, r *model.Response) {
		if n == 5 {
			r.Model = "another"
		}
	}
	a, e := f.Capability(t.Context(), first)
	must(t, e)
	if a.SamplePassed.Passed || len(a.Steps) != 5 || a.Steps[4].Passed {
		t.Fatal(string(encode(a)))
	}
	_, e = f.Probe(t.Context(), first.Settings, refs.Study{ID: "t01", Synthetic: true})
	must(t, e)
	second := first
	second.RequestID = "second"
	f.edit = func(n int, r *model.Response) {
		if n == 2 {
			r.Text = "不是要求的 JSON"
		}
	}
	_, e = f.Capability(t.Context(), second)
	must(t, e)
	n := f.sent()
	a, e = f.Capability(t.Context(), first)
	must(t, e)
	if a.SamplePassed.Passed || a.Steps[4].Passed || f.sent() != n {
		t.Fatal(string(encode(a)))
	}
	if _, e = f.Create(f.request("formal", "capability/model_pass.json")); !errors.Is(e, ErrAccess) {
		t.Fatal(e)
	}
}

// A capability test waits for the decisions that its preview needs.
func TestCapabilityRisk(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.capability("sample", "capability/model_pass.json")
	peer := f.settings("two", "model/normal.json")
	peer.Model.Vendor = "other"
	f.permit("summary", append([]string{"resume_after_risk"}, actions...), q.Settings, peer)
	f.republish(func(p *policy.Policy) { p.Risks = []string{"preview"} })
	for _, kind := range []string{"tool_call", "preview"} {
		for range 2 {
			a, e := f.Capability(t.Context(), q)
			if !errors.Is(e, jobs.ErrUnverified) || f.sent() != 3 {
				t.Fatal(kind, f.sent(), e, string(encode(a)))
			}
		}
		active, e := f.s.Active()
		must(t, e)
		i := slices.IndexFunc(active, func(j *jobs.Job) bool { return j.Waiting == "paused" })
		if i < 0 || active[i].Kind != kind {
			t.Fatal(string(encode(active)))
		}
		checks := f.reviewed(active[i].ID, peer)
		f.open()
		_, e = f.Approve(t.Context(), active[i].ID, checks, true, "已核对")
		must(t, e)
	}
	a, e := f.Capability(t.Context(), q)
	must(t, e)
	if !a.SamplePassed.Passed || f.sent() != 5 || f.count("preview") != 1 {
		t.Fatal(f.sent(), f.count("preview"), string(encode(a)))
	}
}

// An opinion that arrived is entered once, also if the program ended before it
// could be. Nobody is asked a second time.
func TestReviewInterrupted(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.request("reviewed", "model/normal.json")
	peer := f.settings("two", "peer.json")
	peer.Model.Vendor = "other"
	must(t, os.WriteFile(peer.Script, []byte(`{"turns":[{"expect":{"tools":[],"contains":"propose"},"response":{"text":"agree\n范围只有本组。","tool_calls":[],"usage":{"input_tokens":1,"output_tokens":1},"request_id":"synthetic-peer-1"}}]}`), 0600))
	f.permit("summary", append([]string{"resume_after_risk"}, actions...), q.Settings, peer)
	f.trust(q.Settings, peer)
	// A review is a model turn too, and here the policy stops those as well.
	f.republish(func(p *policy.Policy) { p.Risks = []string{"propose"} })
	id := f.start(q)
	st := f.advance(id, "waiting", "paused")
	f.republish(func(p *policy.Policy) { p.Risks = []string{"propose", "model_call"} })
	who := Reviewer{Settings: peer, Base: q.Base, Fields: q.Fields}
	must(t, f.Review(t.Context(), "ask-1", st.Job, who))
	risk, e := policy.RiskState(f.s, st.Job)
	must(t, e)
	review := jobs.ID(risk.Review.RequestID)
	if risk.Status != policy.AwaitingApproval || f.job(review).Waiting != "paused" {
		t.Fatal(risk.Status, f.job(review))
	}
	before := f.sent()
	cut := errors.New("cut")
	f.fault = func(name string) error {
		if name == "review-answered" {
			return cut
		}
		return nil
	}
	checks := policy.Checks{Snapshot: policy.Snapshot(f.s)}
	if e = f.ContinueReview(t.Context(), review, who, checks, "同意复核"); !errors.Is(e, cut) {
		t.Fatal(e)
	}
	f.fault = nil
	if f.sent() != before+1 {
		t.Fatal(f.sent(), before)
	}
	if r, e := policy.RiskState(f.s, st.Job); e != nil || policy.Verdict(f.s, r) != nil {
		t.Fatal("an opinion without a finished job counts", r, e)
	}
	// It leaves no trace in the record of the risk either.
	name := f.work + "/policy/risks/" + st.Job + ".json"
	was, e := os.ReadFile(name)
	must(t, e)
	if e = f.conclude(st.Job); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
	if now, e := os.ReadFile(name); e != nil || !bytes.Equal(was, now) {
		t.Fatal(string(now), e)
	}
	// The job never got its receipt. Nobody may guess it, so asking again is
	// refused until the researcher settled that one.
	f.open()
	must(t, f.s.Recover())
	if e = f.Review(t.Context(), "ask-2", st.Job, who); e == nil || f.sent() != before+1 || f.job(review).Exec != "unverified" {
		t.Fatal(e, f.sent())
	}
	must(t, f.s.Resolve(review, jobs.Resolution{Outcome: "failed", AcceptRisk: true, Reason: "没有收到回执"}))
	// The old answer is none now. A new review asks once more, and only what
	// that one says counts.
	f.edit = func(_ int, r *model.Response) { r.Text = "disagree\n先核对账号。" }
	f.republish(func(p *policy.Policy) { p.Risks = []string{"propose"} })
	must(t, f.Review(t.Context(), "ask-3", st.Job, who))
	if f.sent() != before+2 {
		t.Fatal(f.sent())
	}
	if risk, e = policy.RiskState(f.s, st.Job); e != nil {
		t.Fatal(e)
	}
	if v := policy.Verdict(f.s, risk); v == nil || v.Conclusion != policy.Disagree || v.ReviewID == review {
		t.Fatal(v, risk.Status)
	}
}

// A reviewer sees the risk and the step that it stopped. The rest of the task
// stays here, and a proposal that is no longer the one on record is not sent.
func TestReviewSeesTheStep(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"propose", "preview"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			const aside = "与这一步无关的安排"
			q := f.request("reviewed", "model/normal.json")
			q.Goal += "另有" + aside + "。"
			peer := f.settings("two", "peer.json")
			peer.Model.Vendor = "other"
			must(t, os.WriteFile(peer.Script, []byte(`{"turns":[{"expect":{"tools":[],"contains":"`+action+`"},"response":{"text":"agree\n范围只有本组。","tool_calls":[],"usage":{"input_tokens":1,"output_tokens":1},"request_id":"synthetic-peer-1"}}]}`), 0600))
			f.permit("summary", append([]string{"resume_after_risk"}, actions...), q.Settings, peer)
			f.trust(q.Settings, peer)
			f.republish(func(p *policy.Policy) { p.Risks = []string{action} })
			st := f.advance(f.start(q), "waiting", "paused")
			who := Reviewer{Settings: peer, Base: q.Base, Fields: q.Fields}
			before := f.sent()
			if p := f.aliased("$group"); p != nil {
				name := f.work + "/proposals/" + p.ID + "/proposal.json"
				whole, e := os.ReadFile(name)
				must(t, e)
				for _, field := range []string{"purpose", "reason", "changes"} {
					var x map[string]any
					must(t, json.Unmarshal(whole, &x))
					x[field] = map[string]any{"purpose": "换过的目的", "reason": "换过的理由", "changes": []any{}}[field]
					must(t, os.WriteFile(name, encode(x), 0600))
					if e = f.Review(t.Context(), "ask-4", st.Job, who); e == nil || f.sent() != before {
						t.Fatal("told about another proposal", field, e, f.sent()-before)
					}
				}
				must(t, os.WriteFile(name, whole, 0600))
				risk, e := policy.RiskState(f.s, st.Job)
				if must(t, e); policy.Verdict(f.s, risk) != nil {
					t.Fatal("a refused review has a result")
				}
			}
			must(t, f.Review(t.Context(), "ask-5", st.Job, who))
			if f.sent() != before+1 {
				t.Fatal(f.sent() - before)
			}
			told := string(f.bodies[before])
			if strings.Contains(told, aside) || strings.Contains(told, "另有") {
				t.Error("told about the rest of the task", told)
			}
			for _, word := range []string{action, "08-2025-05", "group"} {
				if !strings.Contains(told, word) {
					t.Error("not told", word, told)
				}
			}
		})
	}
}

func TestOpinion(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]verdict{
		"agree\n可以":           {policy.Agree, "可以"},
		" Disagree \n\n缺账号\n": {policy.Disagree, "缺账号"},
		"unsure\n看不出":         {policy.Unsure, "看不出"},
		"agree":               {policy.Unsure, "复核者只写了 agree，没有理由"},
		"I agree\n可以":         {policy.Unsure, "I agree\n可以"},
		"":                    {policy.Unsure, ""},
	} {
		if got := opinion(text); got != want {
			t.Errorf("%q: %+v", text, got)
		}
	}
}

// Half an answer, or one from another model, is no opinion. A reason with
// restricted text is not kept, but the opinion is.
func TestReviewAnswers(t *testing.T) {
	t.Parallel()
	for name, x := range map[string]struct {
		edit   func(*model.Response)
		want   policy.Conclusion
		reason string
	}{
		"plain":   {func(*model.Response) {}, policy.Disagree, "范围太大。"},
		"cut":     {func(r *model.Response) { r.Cut = true }, "", ""},
		"another": {func(r *model.Response) { r.Model = "fixture-one" }, "", ""},
		"text":    {func(r *model.Response) { r.Text = "disagree\n见 " + record }, policy.Disagree, "理由沒有通過披露檢查，沒有保存"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			q := f.request("reviewed", "model/normal.json")
			peer := f.settings("two", "peer.json")
			peer.Model.Vendor = "other"
			must(t, os.WriteFile(peer.Script, []byte(`{"turns":[{"expect":{"tools":[],"contains":"propose"},"response":{"text":"disagree\n范围太大。","tool_calls":[],"usage":{"input_tokens":1,"output_tokens":1},"request_id":"synthetic-peer-1"}}]}`), 0600))
			f.permit("summary", append([]string{"resume_after_risk"}, actions...), q.Settings, peer)
			f.trust(q.Settings, peer)
			f.republish(func(p *policy.Policy) { p.Risks = []string{"propose"} })
			st := f.advance(f.start(q), "waiting", "paused")
			f.edit = func(_ int, r *model.Response) { x.edit(r) }
			before := f.sent()
			asked := f.Review(t.Context(), "ask-6", st.Job, Reviewer{Settings: peer, Base: q.Base, Fields: q.Fields})
			risk, e := policy.RiskState(f.s, st.Job)
			must(t, e)
			v := policy.Verdict(f.s, risk)
			if f.sent() != before+1 || (v == nil) != (x.want == "") || v != nil && (v.Conclusion != x.want || v.Reason != x.reason) {
				t.Fatal(asked, f.sent()-before, v, risk.Status)
			}
			if got := f.job(jobs.ID(risk.Review.RequestID)); got.CostState != "settled" || got.Cost != 2 {
				t.Fatal("it was paid for all the same", got)
			}
			if got := f.everywhere("见 " + record); len(got) != 0 {
				t.Fatal(got)
			}
			// The author never becomes the reviewer.
			if e := f.Review(t.Context(), "ask-7", st.Job, Reviewer{Settings: q.Settings, Base: q.Base, Fields: q.Fields}); e == nil && v == nil {
				t.Fatal("reviewed by the author")
			}
		})
	}
}
