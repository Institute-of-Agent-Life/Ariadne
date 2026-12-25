package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func agentSetup(t *testing.T) (*fixture, *Proposal, Agent, policy.Policy) {
	f := setup(t, "t01", "base", nil)
	p := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"}))
	m, e := f.policyObject(&jobs.Job{Binding: jobs.Binding{Proposal: p.ID, ContentSHA256: p.ContentSHA256}})
	must(t, e)
	a := Agent{Executor: confirmedAgent(t, f.Jobs(), policy.Executor{Kind: "cli", Model: policy.Model{Vendor: "synthetic", Name: "fixture", Version: "1"}}).Fingerprint(), GrantIDs: []string{"view", "execute"}, PolicyVersion: 1}
	pol := policy.Policy{Study: "t01", Synthetic: jobs.Synthetic, Channels: map[string]policy.Channel{"test": {Fingerprint: a.Executor, Autonomy: "trial", Egress: "summary"}}}
	for i, action := range []string{"preview", "run_derived"} {
		pol.Grants = append(pol.Grants, policy.Grant{ID: a.GrantIDs[i], Fingerprint: a.Executor, Action: action, Object: m, ExpiresAt: time.Now().Add(time.Hour)})
	}
	return f, p, a, pol
}

func agentEvidence(t *testing.T, f *fixture, request string, a Agent, blocked bool) *jobs.Job {
	t.Helper()
	s := f.Jobs()
	id := jobs.ID(request)
	j, e := s.Get(id)
	must(t, e)
	var req jobs.Binding
	must(t, json.Unmarshal(read(t, f.work+"/requests/"+request+".json"), &req))
	events, e := s.Read(&jobs.Cursor{})
	must(t, e)
	var reg jobs.Job
	var types []string
	for _, ev := range events {
		if ev.JobID != id {
			continue
		}
		types = append(types, ev.Type)
		if ev.Type == "registered" {
			must(t, json.Unmarshal(ev.Data, &reg))
		}
	}
	for _, x := range []jobs.Binding{req, reg.Binding, j.Binding} {
		if a.Step != nil && stepOf(x) != *a.Step {
			t.Fatalf("wrong step in %s", request)
		}
		if x.Executor != a.Executor || x.PolicyVersion != a.PolicyVersion || !reflect.DeepEqual(x.GrantIDs, a.GrantIDs) {
			t.Fatalf("wrong identity %+v want %+v", x, a)
		}
	}
	stages, _ := os.ReadFile(f.work + "/jobs/" + id + "/stages.jsonl")
	n := bytes.Count(stages, []byte(`"role":"stage"`)) + bytes.Count(stages, []byte(`"role":"preview"`))
	t.Logf("%s id=%s request/registered/job executor=%s policy_version=%d grant_ids=%v events=%v starts=%d", request, id, j.Executor, j.PolicyVersion, j.GrantIDs, types, n)
	if blocked {
		if j.Outcome != "blocked" || n != 0 || strings.Join(types, ",") != "registered,blocked" {
			t.Fatal(j.Outcome, types, n)
		}
		noDebit(t, f, request)
	} else if j.Outcome != "succeeded" || n != 1 {
		t.Fatal(j.Outcome, n)
	}
	if !blocked {
		checkGone(t, f, id)
	}
	return j
}

func noDebit(t *testing.T, f *fixture, id string) {
	for _, file := range []string{"jobs/" + jobs.ID(id) + "/started", "budget/reservations/" + jobs.ID(id) + ".json"} {
		if _, e := f.Dispatcher.work.Stat(file); !os.IsNotExist(e) {
			t.Fatal("unexpected reservation or execution", file)
		}
	}
	names, e := list(f.Dispatcher.work, "authorizations")
	must(t, e)
	for _, a := range names {
		if _, e := f.Dispatcher.work.Stat("authorizations/" + a + "/uses/0/" + id + ".json"); !os.IsNotExist(e) {
			t.Fatal(id)
		}
	}
}

func TestAgentBoundaries(t *testing.T) {
	f, p, a, pol := agentSetup(t)
	must(t, policy.Publish(f.Jobs(), pol, true, 0))
	for i, kind := range []string{"empty", "local", "missing", "model", "script", "selection", "version", "scope", "expired", "revoked"} {
		t.Run(kind, func(t *testing.T) {
			bad := a
			var next policy.Policy
			must(t, json.Unmarshal(encode(pol), &next))
			g := &next.Grants[0]
			switch kind {
			case "empty":
				bad.Executor = ""
			case "local":
				bad.Executor = sum([]byte("ariadne-local"))
			case "missing":
				bad.GrantIDs = []string{}
			case "model":
				bad.Executor = confirmedAgent(t, f.Jobs(), policy.Executor{Kind: "cli", Model: policy.Model{Vendor: "synthetic", Name: "other", Version: "1"}}).Fingerprint()
			case "script":
				g.Object.Scripts = []string{sum(nil)}
			case "selection":
				g.Object.Selection = "other"
			case "version":
				g.Object.SelectionVersion++
			case "scope":
				g.Object.Scopes = []string{"record"}
			case "expired":
				g.ExpiresAt = time.Now().Add(-time.Hour)
			case "revoked":
				next.Grants = nil
			}
			must(t, policy.Publish(f.Jobs(), next, true, i+1))
			id := "deny-" + kind
			v, e := f.AgentPreview(bad, id, p.ID)
			if e == nil {
				t.Fatalf("unauthorized preview actually executed: version=%d status=%s", v.Version, v.Status)
			}
			t.Log(kind, e)
			if kind == "empty" || kind == "local" {
				if _, e := f.Dispatcher.work.Stat("requests/" + id + ".json"); !os.IsNotExist(e) {
					t.Fatal("registered reserved identity")
				}
				noDebit(t, f, id)
			} else {
				agentEvidence(t, f, id, bad, true)
			}
		})
	}
}

func TestAgentRun(t *testing.T) {
	f, p, a, pol := agentSetup(t)
	must(t, policy.Publish(f.Jobs(), pol, true, 0))
	v, e := f.AgentPreview(a, "first", p.ID)
	must(t, e)
	agentEvidence(t, f, "first", a, false)
	req := Request{Proposal: p.ID, RequestedBy: "test", RequestID: "no-auth"}
	_, e = f.AgentRun(a, req)
	denied(t, e)
	noDebit(t, f, req.RequestID)
	if !bytes.Contains(read(t, f.work+"/refusals.jsonl"), []byte(req.RequestID)) {
		t.Fatal("no refusal")
	}
	auth, e := f.Authorize("synthetic", "", []Item{{Proposal: p.ID, Version: v.Version}}, 2)
	must(t, e)
	req.Authorization = auth.ID
	for i, g := range [][]string{{}, {"view"}} {
		req.RequestID = fmt.Sprintf("no-run-%d", i)
		bad := a
		bad.GrantIDs = g
		r, e := f.AgentRun(bad, req)
		if e == nil {
			t.Fatalf("run without grant %+v", r)
		}
		agentEvidence(t, f, req.RequestID, bad, true)
	}
	req.RequestID = "agent-run"
	r, e := f.AgentRun(a, req)
	must(t, e)
	checkCount(t, f, r, 980)
	t.Logf("agent preview v%d run=%s status=%s kept=980", v.Version, r.Run, r.Status)
	agentEvidence(t, f, req.RequestID, a, false)
	f.reopen(t)
	defer f.Close()
	for i := 0; i < 3; i++ {
		other := a
		if i == 1 {
			other.Executor = sum(nil)
		} else if i == 2 {
			other.GrantIDs = []string{"execute"}
		}
		w, e := f.AgentPreview(other, "first", p.ID)
		s, err := f.AgentRun(other, req)
		if i == 0 {
			must(t, e)
			must(t, err)
			if !reflect.DeepEqual(v, w) || *s != *r {
				t.Fatal(w, s)
			}
		} else if !errors.Is(e, ErrConflict) || !errors.Is(err, ErrConflict) {
			t.Fatal(e, err)
		}
	}
	// Only one use of this grant remains in history. Lower the grant
	// limit to one without changing the P03 authorization's second slot.
	pol.Grants[1].Limits.Count = 1
	must(t, policy.Publish(f.Jobs(), pol, true, 1))
	req.RequestID = "over-grant"
	_, e = f.AgentRun(a, req)
	if !errors.Is(e, budget.ErrLimit) {
		t.Fatal("wrong grant count", e)
	}
	agentEvidence(t, f, req.RequestID, a, true)
	pol.Grants[1].Limits.Count = 2
	must(t, policy.Publish(f.Jobs(), pol, true, 2))
	req.RequestID = "again"
	_, e = f.AgentRun(a, req)
	must(t, e)
	slots, e := list(f.Dispatcher.work, "authorizations/"+auth.ID+"/uses/0")
	must(t, e)
	if len(slots) != 2 {
		t.Fatal(slots)
	}
}

func TestAgentRegistrationRecovery(t *testing.T) {
	f, p, a, pol := agentSetup(t)
	must(t, policy.Publish(f.Jobs(), pol, true, 0))
	v, e := f.AgentPreview(a, "agent-check", p.ID)
	must(t, e)
	auth, e := f.Authorize("test", "", []Item{{Proposal: p.ID, Version: v.Version}}, 1)
	must(t, e)
	req := Request{Proposal: p.ID, Authorization: auth.ID, RequestID: "recover-agent", RequestedBy: "synthetic"}
	for i, fp := range []string{"", policy.Local()} {
		bad := a
		bad.Executor = fp
		r := req
		r.RequestID = fmt.Sprint("reserved-", i)
		_, e = f.AgentRun(bad, r)
		if !errors.Is(e, ErrInvalid) {
			t.Fatal(e)
		}
		noDebit(t, f, r.RequestID)
		if _, e = os.Stat(f.work + "/requests/" + r.RequestID + ".json"); !os.IsNotExist(e) {
			t.Fatal(e)
		}
	}
	f.interrupt = stopAt("request-synced")
	if _, e = f.AgentRun(a, req); !errors.Is(e, errStopped) {
		t.Fatal(e)
	}
	f.reopen(t)
	defer f.Close()
	must(t, f.Jobs().Recover())
	r, e := f.AgentRun(a, req)
	must(t, e)
	if r.Status != "abandoned" {
		t.Fatal(r)
	}
	noDebit(t, f, req.RequestID)
	req.RequestID = "retry-new"
	r, e = f.AgentRun(a, req)
	must(t, e)
	checkCount(t, f, r, 980)
	st, e := f.ProposalStatus(p.ID)
	must(t, e)
	if len(st.Authorizations) != 1 || st.Authorizations[0].Used != 1 {
		t.Fatal(st.Authorizations)
	}
}

func TestAgentRiskPipeline(t *testing.T) {
	f, p, a, pol := agentSetup(t)
	dir := t.TempDir()
	must(t, os.CopyFS(dir+"/agents", os.DirFS("../../examples/p04-agents")))
	identity := func(name string) policy.Executor {
		var v struct{ Executor policy.Executor }
		must(t, json.Unmarshal(read(t, dir+"/agents/reviewers/"+name+".json"), &v))
		return confirmedAgent(t, f.Jobs(), v.Executor)
	}
	author, peer := identity("a"), identity("b")
	fp := peer.Fingerprint()
	a.Executor = author.Fingerprint()
	a.GrantIDs = append(a.GrantIDs, "resume")
	pol.Channels["test"] = policy.Channel{Fingerprint: a.Executor, Autonomy: "trial", Egress: "summary"}
	pol.Channels["peer"] = policy.Channel{Fingerprint: fp, Autonomy: "trial", Egress: "summary"}
	for i := range pol.Grants {
		pol.Grants[i].Fingerprint = a.Executor
	}
	g := pol.Grants[0]
	g.Action = "resume_after_risk"
	g.ID = "resume"
	pol.Grants = append(pol.Grants, g)
	g.Fingerprint = fp
	g.ID = "review"
	g.Action = "model_call"
	pol.Grants = append(pol.Grants, g)
	pol.Risks = []string{"preview"}
	s := f.Jobs()
	must(t, policy.Publish(s, pol, true, 0))
	must(t, budget.Publish(s, budget.Config{Prices: map[string]int64{"peer/model_call": 0}}, true, 0))
	_, e := f.AgentPreview(a, "risk", p.ID)
	if !errors.Is(e, jobs.ErrRisk) {
		t.Errorf("risk not exposed to caller %v", e)
	}
	id := jobs.ID("risk")
	noDebit(t, f, "risk")
	f.reopen(t)
	defer f.Close()
	s = f.Jobs()
	must(t, s.Recover())
	probe := func(id string) (policy.Executor, error) {
		if id == fp {
			return peer, nil
		}
		return author, nil
	}
	must(t, policy.Review(s, id, fp, probe, func(b jobs.Binding) (*jobs.Job, error) {
		review := f.Jobs()
		return review.ExecuteExternal(b, func(j *jobs.Job) error {
			must(t, review.Accept(j.ID, "fake"))
			must(t, review.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}))
			return review.Settle(j.ID, "fake", 0)
		})
	}))
	risk, e := policy.RiskState(s, id)
	must(t, e)
	must(t, policy.RecordReview(s, policy.ReviewResult{RiskID: id, ReviewID: jobs.ID(risk.Review.RequestID), Reviewer: fp, Checkpoint: risk.Checkpoint, Inputs: risk.Inputs, Conclusion: policy.Agree, Reason: "合成複核"}))
	check := policy.Checks{Identify: probe, Snapshot: func(j *jobs.Job) (string, string, error) {
		q, b, e := f.checked(j.Proposal)
		if e != nil {
			return "", "", e
		}
		return q.ContentSHA256, b.RunSHA256, nil
	}}
	_, e = policy.Resume(s, id, check, false, "")
	denied(t, e)
	noDebit(t, f, "risk")
	if risk.Object.WallSeconds != 60 {
		t.Fatal("preview duration", risk.Object.WallSeconds)
	}
	cfg, e := budget.Current(s)
	must(t, e)
	progress, e := budget.Status(s, refs.Study{ID: "t01", Synthetic: true}, "")
	must(t, e)
	cfg.Studies = map[string]budget.Limits{"t01@synthetic": {Seconds: progress.Seconds + 2}}
	must(t, budget.Publish(s, cfg, true, 1))
	_, e = policy.Resume(s, id, check, true, "合成批准")
	denied(t, e)
	pending, e := policy.RiskState(s, id)
	must(t, e)
	job, e := s.Get(id)
	must(t, e)
	if pending.Approved || job.Waiting != "paused" {
		t.Fatal("2 seconds admitted a 60 second preview")
	}
	noDebit(t, f, "risk")
	cfg.Studies = nil
	must(t, budget.Publish(s, cfg, true, 2))
	_, e = policy.Resume(s, id, check, true, "合成批准")
	must(t, e)
	_, e = policy.Resume(s, id, check, true, "合成批准")
	denied(t, e)
	v, e := f.AgentPreview(a, "risk", p.ID)
	must(t, e)
	if v.Version != 1 || v.Status != "succeeded" {
		t.Fatal(v)
	}
	j, e := s.Get(id)
	must(t, e)
	if j.Outcome != "succeeded" {
		t.Fatal(j)
	}
	if bytes.Count(read(t, f.work+"/jobs/"+id+"/stages.jsonl"), []byte(`"role":"preview"`)) != 1 {
		t.Fatal("not unique")
	}
	checkGone(t, f, id)
}

func TestAgentChangedScripts(t *testing.T) {
	f, p, a, pol := agentSetup(t)
	content := encode(map[string]any{"job": "fake-assistant", "files": []map[string]string{{"kind": "code", "path": "scripts/new.py", "op": "add", "after_sha256": sum([]byte("new script"))}}})
	must(t, write(f.Dispatcher.work, "code_changes/ch1.json", content))
	s := f.Jobs()
	for i, kind := range []string{"preview", "run"} {
		b := jobBinding("code-"+kind, kind, p.ID, p.ContentSHA256, nil)
		b.Executor = a.Executor
		b.PolicyVersion = 1
		b.GrantIDs = a.GrantIDs
		b.CodeChange = "ch1"
		j := &jobs.Job{ID: jobs.ID(b.RequestID), Binding: b}
		g := &pol.Grants[i]
		if kind == "preview" {
			g.Object.Scripts = append(g.Object.Scripts, sum([]byte("new script")))
		}
		must(t, policy.Publish(s, pol, true, 2*i))
		if e := s.Check(j); !errors.Is(e, policy.ErrDenied) {
			t.Fatal("accepted incomplete grant", kind, e)
		} else {
			t.Log(kind, "incomplete grant", e)
		}
		noDebit(t, f, b.RequestID)
		g.Object.ChangeSHA256 = sum(content)
		if kind == "run" {
			g.Object.Scripts = append(g.Object.Scripts, sum([]byte("new script")))
		}
		must(t, policy.Publish(s, pol, true, 2*i+1))
		if e := s.Check(j); e != nil {
			t.Error("complete grant rejected", kind, e)
		}
	}
}

func confirmedAgent(t *testing.T, s *jobs.Store, x policy.Executor) policy.Executor {
	t.Helper()
	x.Workdir = t.TempDir()
	x.Tool.Path = t.TempDir() + "/tool"
	x.Tool.Name = "test"
	x.Tool.Version = "1"
	must(t, os.WriteFile(x.Tool.Path, []byte("synthetic"), 0700))
	x, e := policy.Measure(x, nil)
	must(t, e)
	must(t, policy.ConfirmExecutor(s, x, true))
	return x
}
