package agent

import (
	"context"
	"encoding/json"
	"errors"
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
	for _, action := range []string{"model_call", "propose", "run_derived"} {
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
				if _, e := f.Approve(t.Context(), st.Job, checks, true, "已核对"); e == nil {
					t.Fatal("approved without a review")
				}
				x, e := f.executor(peer)
				must(t, e)
				finish := func(j *jobs.Job) error {
					return errors.Join(f.s.Accept(j.ID, "review"), f.s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}), f.s.Settle(j.ID, "review", 0))
				}
				e = policy.Review(f.s, st.Job, x.Fingerprint(), checks.Identify, func(b jobs.Binding) (*jobs.Job, error) { return f.s.ExecuteExternal(b, finish) })
				risk, bad := policy.RiskState(f.s, st.Job)
				must(t, bad)
				review := jobs.ID(risk.Review.RequestID)
				if e == nil && f.job(review).Waiting == "paused" {
					// The review is a model turn too and waits for its own approval.
					_, e = policy.ResumeExternal(f.s, review, checks, true, "同意複核", finish)
				}
				if e != nil {
					risk, _ := policy.RiskState(f.s, review)
					t.Fatal(e, string(encode(risk)), string(encode(f.job(review))))
				}
				if e = policy.RecordReview(f.s, policy.ReviewResult{RiskID: st.Job, ReviewID: review, Reviewer: x.Fingerprint(), Checkpoint: risk.Checkpoint, Inputs: risk.Inputs, Conclusion: policy.Agree, Reason: "一致"}); e != nil {
					risk, _ := policy.RiskState(f.s, st.Job)
					t.Fatal(e, risk.Reason, string(encode(f.job(review))))
				}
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
		if ok, e := f.readable(view.Spec, view.Task, other); e != nil || ok != want {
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
		a, e := f.Probe(t.Context(), q.Settings, "t01")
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
