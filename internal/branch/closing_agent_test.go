package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestResearcherClaimBytes(t *testing.T) {
	f, p, _, _ := agentSetup(t)
	_, e := f.PreviewRequest("synthetic-owner", p.ID)
	must(t, e)
	var old jobs.PreviewClaim
	const dir = "testdata/p04/claims/"
	must(t, json.Unmarshal(read(t, dir+"claim.json"), &old))
	for name, path := range map[string]string{"claim.json": "preview-claims/synthetic-owner.json", "owner.json": httpPreviewPath(p.ID, 1) + "/owner.json"} {
		b := read(t, f.work+"/"+path)
		fixed := strings.NewReplacer(p.ID, old.Proposal, p.ContentSHA256, old.Content).Replace(string(b))
		if fixed != string(read(t, dir+name)) {
			t.Fatal(name)
		}
		t.Log(name, hash([]byte(fixed)))
	}
}

func TestOwnerIdentity(t *testing.T) {
	for _, pt := range []string{"owner-published", "http-index-synced"} {
		t.Run(pt, func(t *testing.T) {
			f, p, a, pol := agentSetup(t)
			must(t, policy.Publish(f.Jobs(), pol, true, 0))
			f.interrupt = stopAt(pt)
			_, e := f.AgentPreview(a, pt, p.ID)
			if !errors.Is(e, errStopped) {
				t.Fatal(e)
			}
			f.reopen(t)
			defer f.Close()
			for _, which := range []string{"local", "fingerprint", "grants", "version"} {
				t.Run(which, func(t *testing.T) {
					b := a
					switch which {
					case "fingerprint":
						b.Executor = sum(nil)
					case "version":
						b.PolicyVersion++
					case "grants":
						b.GrantIDs = []string{"view"}
					}
					var err error
					if which == "local" {
						_, err = f.PreviewRequest(pt, p.ID)
					} else {
						_, err = f.AgentPreview(b, pt, p.ID)
					}
					if !errors.Is(err, ErrConflict) {
						t.Fatal(err)
					}
					noDebit(t, f, pt)
				})
			}
			for range 2 {
				v, e := f.AgentPreview(a, pt, p.ID)
				must(t, e)
				if v.Version != 1 {
					t.Fatal(v.Version)
				}
			}
			agentEvidence(t, f, pt, a, false)
		})
	}
}

func TestRefusalPrivacy(t *testing.T) {
	f, p, a, pol := agentSetup(t)
	must(t, policy.Publish(f.Jobs(), pol, true, 0))
	secret := "没问我就把内容改了，想要自己选。"
	for _, k := range []string{"RequestID", "Proposal", "Authorization", "RequestedBy"} {
		t.Run(k, func(t *testing.T) {
			req := Request{RequestID: "legal-" + k, Proposal: p.ID, Authorization: "absent", RequestedBy: "synthetic"}
			switch k {
			case "RequestID":
				req.RequestID = secret
			case "Proposal":
				req.Proposal = secret
			case "Authorization":
				req.Authorization = secret
			case "RequestedBy":
				req.RequestedBy = secret
			}
			_, err := f.AgentRun(a, req)
			if err == nil || strings.Contains(err.Error(), secret) {
				t.Fatal("unsafe error")
			}
			for _, name := range []string{"refusals.jsonl", "events.jsonl"} {
				b, _ := os.ReadFile(f.work + "/" + name)
				if bytes.Contains(b, []byte(secret)) {
					t.Fatal(name)
				}
			}
			b := read(t, f.work+"/refusals.jsonl")
			lines := bytes.Split(bytes.TrimSpace(b), []byte("\n"))
			var got Refusal
			must(t, json.Unmarshal(lines[len(lines)-1], &got))
			if got.RequestedBy != a.Executor || k != "RequestID" && got.RequestID != req.RequestID || k != "Proposal" && (got.Scope != p.Scope || got.Proposal != p.ID) {
				t.Fatal("missing verified ID")
			}
			opaque := func(x string) string { return "sha256:" + hash([]byte(x))[:16] }
			if k == "RequestID" && got.RequestID != opaque(secret) || k == "Proposal" && (got.Proposal != opaque(secret) || got.Scope != "") || len(got.AuthorizationsChecked) != 1 || got.AuthorizationsChecked[0] != opaque(req.Authorization) {
				t.Fatal("invalid field not redacted")
			}
		})
	}
	t.Run("verified", func(t *testing.T) {
		req := f.authorize(t, p)
		blocked := a
		blocked.GrantIDs = []string{"view"}
		if _, e := f.AgentRun(blocked, req); !errors.Is(e, policy.ErrDenied) {
			t.Fatal(e)
		}
		lines := bytes.Split(bytes.TrimSpace(read(t, f.work+"/refusals.jsonl")), []byte("\n"))
		var got Refusal
		must(t, json.Unmarshal(lines[len(lines)-1], &got))
		if got.RequestedBy != a.Executor || got.RequestID != req.RequestID || got.Proposal != req.Proposal || got.Scope != p.Scope || len(got.AuthorizationsChecked) != 1 || got.AuthorizationsChecked[0] != req.Authorization || got.Reason != "denied" {
			t.Fatal("valid reference lost")
		}
		req.RequestID = "verified-success"
		if _, e := f.AgentRun(a, req); e != nil {
			t.Fatal(e)
		}
		agentEvidence(t, f, req.RequestID, a, false)
	})
}

func TestAgentMeasurement(t *testing.T) {
	for _, kind := range []string{"preview", "run"} {
		t.Run(kind, func(t *testing.T) {
			f, p, a, pol := agentSetup(t)
			s := f.Jobs()
			must(t, policy.Publish(s, pol, true, 0))
			var x policy.Executor
			path := f.work + "/policy/executors/" + a.Executor + ".json"
			data := read(t, path)
			must(t, json.Unmarshal(data, &x))
			req := f.authorize(t, p)
			for _, when := range []string{"before", "run-lock"} {
				for _, what := range []string{"tool", "workdir", "record", "device", "suggest", "simulate"} {
					if what == "simulate" && kind == "preview" {
						continue
					}
					t.Run(when+"/"+what, func(t *testing.T) {
						id := when + "-" + what
						change := func() {
							switch what {
							case "device":
								if when == "before" {
									f.Configure = func(s *jobs.Store) {
										policy.AttachVerified(s, f.policyObject, func() (string, error) { return "wrong", nil })
									}
									t.Cleanup(func() { f.Configure = nil })
								} else {
									x.DeviceID = "wrong"
									save(t, path, x)
									t.Cleanup(func() { must(t, os.WriteFile(path, data, 0600)); must(t, json.Unmarshal(data, &x)) })
								}
							case "tool":
								b := read(t, x.Tool.Path)
								must(t, os.WriteFile(x.Tool.Path, []byte("other"), 0700))
								t.Cleanup(func() { must(t, os.WriteFile(x.Tool.Path, b, 0700)) })
							case "workdir":
								must(t, os.Remove(x.Workdir))
								t.Cleanup(func() { must(t, os.Mkdir(x.Workdir, 0700)) })
							case "record":
								must(t, os.Remove(path))
								t.Cleanup(func() { must(t, os.WriteFile(path, data, 0600)) })
							default:
								cur, e := policy.Current(s, refs.Study{ID: "t01", Synthetic: true})
								must(t, e)
								ch := cur.Channels["test"]
								ch.Autonomy = what
								cur.Channels["test"] = ch
								must(t, policy.Publish(s, cur, true, cur.Version))
								t.Cleanup(func() { must(t, policy.Publish(s, pol, true, cur.Version+1)) })
							}
						}
						if when == "before" {
							change()
						} else {
							f.interrupt = func(pt string) error {
								if pt == "run-lock" {
									change()
								}
								return nil
							}
							t.Cleanup(func() { f.interrupt = nil })
						}
						var err error
						if kind == "preview" {
							_, err = f.AgentPreview(a, id, p.ID)
						} else {
							req.RequestID = id
							var res *Result
							res, err = f.AgentRun(a, req)
							if err == nil && res.Status == "abandoned" {
								err = policy.ErrDenied
							}
						}
						if err == nil {
							t.Fatal("launched")
						}
						f.interrupt = nil
						must(t, f.Jobs().Recover())
						noDebit(t, f, id)
					})
				}
			}
			if kind == "preview" {
				_, e := f.AgentPreview(a, "good", p.ID)
				must(t, e)
			} else {
				req.RequestID = "good"
				_, e := f.AgentRun(a, req)
				must(t, e)
			}
			agentEvidence(t, f, "good", a, false)
		})
	}
}

func TestAuthorizationContinuation(t *testing.T) {
	f, p, a, pol := agentSetup(t)
	s := f.Jobs()
	must(t, policy.Publish(s, pol, true, 0))
	rawStore := &jobs.Store{Root: s.Root}
	wire := budget.Request{Study: "t01", Synthetic: jobs.Synthetic, Channel: "test", Seconds: 1}
	rawStore.Reserve = func(j *jobs.Job) error { return budget.Reserve(rawStore, j, wire) }
	rawStore.Charge = func(j *jobs.Job, k string, n int64) error { return budget.Charge(rawStore, j, k, n) }
	block := func(id, task string, kind jobs.StudyKind) *jobs.Job {
		wire.Synthetic = kind
		defer func() { wire.Synthetic = jobs.Synthetic }()
		must(t, s.Locked(func() error {
			return s.Task(jobs.Task{ID: task, Study: "t01", Synthetic: kind, Goal: "analyst", Channel: "test"})
		}))
		parent, e := rawStore.ExecuteExternal(jobs.Binding{TaskID: task, Kind: "model_turn", RequestID: "parent-" + id, StepKey: "p", OriginStep: "p-" + id, ContextID: "ctx", ContextSHA256: sum(nil)}, func(j *jobs.Job) error {
			must(t, rawStore.Accept(j.ID, "p"))
			must(t, rawStore.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}))
			return rawStore.Settle(j.ID, "p", 0)
		})
		must(t, e)
		x, e := s.BlockRun(jobs.Binding{TaskID: task, Kind: "tool_call", Tool: "request_run", ArgumentsSHA256: sum(nil), CallID: id, Parent: parent.ID, OriginStep: "origin", RequestID: id, StepKey: id, Executor: a.Executor, GrantIDs: a.GrantIDs, PolicyVersion: 1}, []string{"authorization"})
		must(t, e)
		if x.Outcome != "blocked" {
			t.Fatal(x.Outcome)
		}
		return x
	}
	prior := block("request-run", "task", jobs.Synthetic)
	foreign := block("foreign", "other-task", jobs.Synthetic)
	unblocked, e := rawStore.ExecuteExternal(jobs.Binding{TaskID: "task", Parent: prior.Parent, Kind: "tool_call", Tool: "request_run", CallID: "ok", ArgumentsSHA256: sum(nil), RequestID: "success", OriginStep: "origin", StepKey: "successful-tool"}, func(j *jobs.Job) error {
		must(t, rawStore.Accept(j.ID, "synthetic"))
		must(t, rawStore.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}))
		return rawStore.Settle(j.ID, "synthetic", 0)
	})
	must(t, e)
	if unblocked.Outcome != "succeeded" {
		t.Fatal(unblocked.Outcome)
	}
	step := Step{TaskID: "task", Parent: prior.ID, StepKey: "preview", OriginStep: "view"}
	a.Step = &step
	v, e := f.AgentPreview(a, "view", p.ID)
	must(t, e)
	agentEvidence(t, f, "view", a, false)
	auth, e := f.Authorize("synthetic", "", []Item{{Proposal: p.ID, Version: v.Version}}, 1)
	must(t, e)
	req := Request{Proposal: p.ID, Authorization: auth.ID, RequestID: "continue", RequestedBy: "test"}
	step.OriginStep = prior.OriginStep
	step.Continues = prior.ID
	step.StepKey = "formal"
	for _, bad := range []string{"origin", "foreign", "not-blocked"} {
		t.Run(bad, func(t *testing.T) {
			b := step
			switch bad {
			case "origin":
				b.OriginStep = "wrong"
			case "foreign":
				b.Continues = foreign.ID
			case "not-blocked":
				b.Continues = unblocked.ID
			}
			wrong := a
			wrong.Step = &b
			if _, e := f.AgentRun(wrong, req); !errors.Is(e, ErrConflict) {
				t.Fatal(e)
			}
			if _, e := s.Root.Stat("requests/continue.json"); !os.IsNotExist(e) {
				t.Fatal("registered")
			}
		})
	}
	// The real study with the id of this one is another study, and an earlier
	// task does not say which of the two it is for.
	for task, want := range map[string]error{"twin-task": ErrConflict, "earlier-task": jobs.ErrUnverified} {
		t.Run(task, func(t *testing.T) {
			tool := block(task, task, map[string]jobs.StudyKind{"twin-task": jobs.Real, "earlier-task": jobs.Synthetic}[task])
			file := "tasks/" + task + "/task.json"
			if want != ErrConflict {
				raw, e := s.Root.ReadFile(file)
				must(t, e)
				earlier := strings.Replace(string(raw), `"synthetic":true,`, "", 1)
				if earlier == string(raw) {
					t.Fatal(earlier)
				}
				must(t, s.Root.WriteFile(file, []byte(earlier), 0600))
			}
			wrong := a
			wrong.Step = &Step{TaskID: task, Parent: tool.ID, StepKey: "formal", OriginStep: tool.OriginStep, Continues: tool.ID}
			if _, e := f.AgentRun(wrong, req); !errors.Is(e, want) {
				t.Fatal(e)
			}
			if _, e := s.Root.Stat("requests/continue.json"); !os.IsNotExist(e) {
				t.Fatal("registered")
			}
			before, e := os.ReadDir(f.work + "/proposals/" + p.ID + "/http-previews")
			must(t, e)
			if _, e = f.AgentPreview(wrong, "view-"+task, p.ID); !errors.Is(e, want) || want != ErrConflict && !strings.Contains(e.Error(), "任务 "+task+" ") {
				t.Fatal(e)
			}
			if after, e := os.ReadDir(f.work + "/proposals/" + p.ID + "/http-previews"); e != nil || len(after) != len(before) {
				t.Fatal("a preview was reserved", e)
			}
		})
	}
	t.Run("unverified-origin", func(t *testing.T) {
		x, e := rawStore.ExecuteExternal(jobs.Binding{TaskID: "task", Kind: "model_turn", ContextID: "ctx", ContextSHA256: sum(nil), RequestID: "unknown", OriginStep: "origin", StepKey: "unknown"}, func(j *jobs.Job) error { return rawStore.Lost(j.ID) })
		must(t, e)
		next := req
		next.RequestID = "gated"
		step.StepKey = "gate-test"
		defer func() { step.StepKey = "formal" }()
		if _, e = f.AgentRun(a, next); !errors.Is(e, ErrConflict) && !errors.Is(e, jobs.ErrConflict) {
			t.Fatal(e)
		}
		noDebit(t, f, next.RequestID)
		rawStore.Release = func(j *jobs.Job) error { return budget.Release(rawStore, j) }
		must(t, rawStore.Resolve(x.ID, jobs.Resolution{Outcome: "abandoned"}))
	})
	r, e := f.AgentRun(a, req)
	must(t, e)
	checkCount(t, f, r, 980)
	f.reopen(t)
	defer f.Close()
	r2, e := f.AgentRun(a, req)
	must(t, e)
	if *r != *r2 {
		t.Fatal("retry")
	}
	j := agentEvidence(t, f, "continue", a, false)
	if stepOf(j.Binding) != step {
		t.Fatal("step")
	}
	t.Logf("pending %s", read(t, f.work+"/pending/"+prior.ID+".json"))
	t.Logf("authorization %s", read(t, f.work+"/authorizations/"+auth.ID+"/authorization.json"))
	for _, id := range []string{"request-run", "continue"} {
		logJob(t, f.Jobs(), id)
	}
	for _, field := range []string{"task", "parent", "step", "origin", "continues"} {
		t.Run("changed-"+field, func(t *testing.T) {
			b := step
			switch field {
			case "task":
				b.TaskID = "different"
			case "parent":
				b.Parent = foreign.ID
			case "step":
				b.StepKey = "different"
			case "origin":
				b.OriginStep = "other"
			case "continues":
				b.Continues = ""
			}
			wrong := a
			wrong.Step = &b
			if _, e := f.AgentRun(wrong, req); !errors.Is(e, ErrConflict) {
				t.Fatal(e)
			}
		})
	}
}

func logJob(t *testing.T, s *jobs.Store, req string) {
	t.Helper()
	id := jobs.ID(req)
	raw, e := s.Root.ReadFile("requests/" + req + ".json")
	must(t, e)
	j, e := s.Get(id)
	must(t, e)
	scrub := func(data []byte) []byte {
		data = bytes.ReplaceAll(data, []byte(s.Root.Name()), []byte("<workspace>"))
		if j.Runs == "" {
			return data
		}
		return bytes.ReplaceAll(data, []byte(j.Runs), []byte("<runs>"))
	}
	t.Logf("request %s", scrub(raw))
	ev, e := s.Read(&jobs.Cursor{})
	must(t, e)
	for _, v := range ev {
		if v.JobID == id {
			t.Logf("event %s", scrub(encode(v)))
		}
	}
	t.Logf("projection %s", scrub(encode(j)))
}

func TestUpgradeMetering(t *testing.T) {
	root := os.Getenv("ARIADNE_B544475")
	if root == "" {
		root = t.TempDir()
		// Replay the original b544475 reservation bytes without copying machine-specific paths.
		for _, id := range []string{"legacy-agent", "synthetic-owner"} {
			must(t, os.MkdirAll(root+"/upgrade/jobs/"+jobs.ID(id), 0700))
		}
		must(t, os.MkdirAll(root+"/upgrade/budget/reservations", 0700))
		held := `{"study":"t01","channel":"test","grant":"view","limits":{},"price":"","local":true,"seconds":1,"amount":0,"start":"2026-12-21T11:51:25.97679Z","usage":{"local":0}}`
		must(t, os.WriteFile(root+"/upgrade/budget/reservations/"+jobs.ID("legacy-agent")+".json", []byte(held), 0600))
	}
	dir, e := os.OpenRoot(root + "/upgrade")
	must(t, e)
	defer dir.Close()
	s := &jobs.Store{Root: dir}
	for range 2 {
		must(t, s.Locked(func() error { return budget.Repair(s) }))
	}
	if os.Getenv("ARIADNE_B544475") != "" {
		_, e = dir.Stat("requests/legacy-agent.json")
		must(t, e)
	}
	var m budget.Metering
	must(t, json.Unmarshal(read(t, root+"/upgrade/budget/metering.json"), &m))
	if len(m.Legacy) != 2 {
		t.Fatal("upgrade list", len(m.Legacy))
	}
	if _, e = dir.Stat("jobs/" + jobs.ID("legacy-agent") + "/commitment.json"); e != nil {
		t.Fatal(e)
	}
	if _, e = dir.Stat("jobs/" + jobs.ID("synthetic-owner") + "/commitment.json"); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}

func TestLocalMeteringBase(t *testing.T) {
	f, p, _, _ := agentSetup(t)
	name := f.runs + "/" + f.base + "/run.json"
	original := read(t, name)
	changed := false
	f.interrupt = func(stage string) error {
		if stage == "registered-synced" {
			changed = true
			return os.WriteFile(name, append(original, '\n'), 0600)
		}
		return nil
	}
	if _, err := f.PreviewRequest("changed", p.ID); !changed || !errors.Is(err, ErrStale) {
		t.Fatal(changed, err)
	}
	noDebit(t, f, "changed")
	f.interrupt = nil
	must(t, os.WriteFile(name, original, 0600))
	_, err := f.PreviewRequest("unchanged", p.ID)
	must(t, err)
}
