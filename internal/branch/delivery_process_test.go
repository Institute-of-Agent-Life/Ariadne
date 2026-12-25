package branch

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestDispatchChild(t *testing.T) {
	dir := os.Getenv("R12_WORK")
	if dir == "" {
		return
	}
	d, e := Open(os.Getenv("R12_RUNS"), dir)
	must(t, e)
	defer d.Close()
	pt := os.Getenv("R12_POINT")
	die := func(stage string) error {
		if stage == pt {
			if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
				return err
			}
			// Keep a timer live until SIGKILL arrives. A bare select can
			// trigger Go's deadlock detector before the kernel delivers it.
			<-time.After(10 * time.Second)
			return errors.New("SIGKILL did not terminate child")
		}
		return nil
	}
	d.interrupt = die
	s := d.Jobs()
	switch op := os.Getenv("R12_OP"); op {
	case "turn":
		o := policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: "hash"}
		policy.Attach(s, func(*jobs.Job) (policy.Object, error) { return o, nil })
		p, e := policy.Current(s, refs.Study{ID: "t01", Synthetic: true})
		must(t, e)
		must(t, s.Locked(func() error {
			return s.Task(jobs.Task{ID: "task", Study: "t01", Synthetic: jobs.Synthetic, Channel: "test"})
		}))
		_, e = s.ExecuteExternal(jobs.Binding{RequestID: "turn", StepKey: "turn", TaskID: "task", OriginStep: "turn", Kind: "model_turn", Executor: p.Channels["test"].Fingerprint, PolicyVersion: 1, GrantIDs: []string{"call"}, ContextID: "ctx", ContextSHA256: sum(nil)}, func(j *jobs.Job) error {
			if e := s.CreateLocked("sent.json", j.ID); e != nil {
				return e
			}
			x := jobs.Turn{Schema: "ariadne.turn/v1", JobID: j.ID, RequestID: j.RequestID, TaskID: j.TaskID, ContextID: j.ContextID, ContextSHA256: j.ContextSHA256, Channel: "test", At: time.Now().UTC(), Provider: "synthetic", Response: jobs.Response{Text: "ok", ToolCalls: []jobs.ToolCall{}}}
			x.Model.Requested = "test"
			x.Model.Reported = "test"
			if os.Getenv("R12_NULL") == "" {
				n := int64(6)
				x.Usage = &n
			}
			if e := s.SaveLocked("tasks/task/turns/"+j.ID+".json", x); e != nil {
				return e
			}
			return die("reply-synced")
		})
		must(t, e)
		t.Fatal("turn did not reach reply-synced")
	case "recover":
		must(t, s.Recover())
	case "revoke", "edit":
		p, e := policy.Current(s, refs.Study{ID: "t01", Synthetic: true})
		must(t, e)
		if os.Getenv("R12_BARRIER") != "" {
			fmt.Println("ready")
			_, e = io.ReadFull(os.Stdin, make([]byte, 1))
			must(t, e)
		}
		if op == "edit" {
			p.Risks = []string{"assist_code"}
		} else {
			p.Grants = nil
		}
		if e = policy.Publish(s, p, true, p.Version); errors.Is(e, jobs.ErrConflict) {
			os.Exit(23)
		}
		must(t, e)
	case "run", "preview":
		var req Request
		must(t, json.Unmarshal([]byte(os.Getenv("R12_REQ")), &req))
		p, e := policy.Current(s, refs.Study{ID: "t01", Synthetic: true})
		must(t, e)
		a := Agent{Executor: p.Channels["test"].Fingerprint, PolicyVersion: 1, GrantIDs: []string{"view", "execute"}}
		if op == "run" {
			_, e = d.AgentRun(a, req)
		} else {
			_, e = d.AgentPreview(a, req.RequestID, req.Proposal)
		}
		if errors.Is(e, budget.ErrLimit) {
			os.Exit(20)
		}
		must(t, e)
	default:
		t.Fatal(op)
	}
}

func child(f *fixture, op, point string, req Request) *exec.Cmd {
	c := exec.Command(os.Args[0], "-test.run=^TestDispatchChild$")
	c.Env = append(os.Environ(), "R12_WORK="+f.work, "R12_RUNS="+f.runs, "R12_OP="+op, "R12_POINT="+point, "R12_REQ="+string(encode(req)))
	return c
}

func exited(t *testing.T, c *exec.Cmd, want int) {
	t.Helper()
	b, e := c.CombinedOutput()
	if c.ProcessState == nil || c.ProcessState.ExitCode() != want || want < 0 && c.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL || syscall.Kill(c.Process.Pid, 0) != syscall.ESRCH {
		t.Fatalf("child: %v %s", e, b)
	}
}

func TestRevocationBoundaries(t *testing.T) {
	for _, pt := range []string{"cost-reserved", "after-debit", "issued", "policy-pending", "policy-version", "policy-stopped", "policy-complete", "republish", "corrupt"} {
		t.Run(pt, func(t *testing.T) {
			f, p, _, pol := agentSetup(t)
			s := f.Jobs()
			must(t, policy.Publish(s, pol, true, 0))
			req := f.authorize(t, p)
			want, e := policy.Current(s, refs.Study{ID: "t01", Synthetic: true})
			must(t, e)
			want.Version++
			want.Grants, want.Stopped = nil, []string{jobs.ID(req.RequestID)}
			cut := pt
			switch pt {
			case "cost-reserved", "after-debit", "issued":
				exited(t, child(f, "run", pt, req), -1)
				exited(t, child(f, "revoke", "", req), 0)
			default:
				exited(t, child(f, "run", "issued", req), -1)
				if pt == "republish" || pt == "corrupt" {
					cut = "policy-pending"
				}
				exited(t, child(f, "revoke", cut, req), -1)
				if pt == "republish" && !errors.Is(policy.Publish(s, pol, true, 1), jobs.ErrConflict) {
					t.Fatal("overwrote pending")
				}
				if pt == "corrupt" {
					path := "policy/pending.json"
					b := read(t, f.work+"/"+path)
					must(t, s.Root.WriteFile(path, []byte("{"), 0600))
					if s.Recover() == nil || policy.Publish(s, pol, true, 1) == nil {
						t.Fatal("torn marker")
					}
					if _, err := f.PreviewRequest("new", p.ID); err == nil {
						t.Fatal("dispatched")
					}
					must(t, s.Root.WriteFile(path, b, 0600))
				}
			}
			for range 2 {
				exited(t, child(f, "recover", "", req), 0)
			}
			latest, e := policy.Current(s, refs.Study{ID: "t01", Synthetic: true})
			must(t, e)
			if latest.Version != 2 || len(latest.Grants) != 0 || !bytes.Equal(encode(want), encode(latest)) {
				t.Fatal("pending policy lost")
			}
			j, e := s.Get(jobs.ID(req.RequestID))
			must(t, e)
			if j.Outcome != "blocked" || j.Exec != "exited" {
				t.Fatal(j.Exec, j.Outcome)
			}
			if raw, err := s.Root.ReadFile("jobs/" + j.ID + "/grant.json"); err == nil && !bytes.Contains(raw, []byte("revoked")) {
				t.Fatal("live grant")
			}
			noDebit(t, f, req.RequestID)
			ev, e := s.Read(&jobs.Cursor{})
			must(t, e)
			count := 0
			for _, x := range ev {
				if x.JobID == j.ID && x.Type == "blocked" {
					count++
				}
			}
			if count != 1 {
				t.Fatal(count)
			}
		})
	}
}

func TestPolicySnapshotProcesses(t *testing.T) {
	for _, first := range []string{"edit", "revoke"} {
		t.Run(first, func(t *testing.T) {
			f, _, _, pol := agentSetup(t)
			must(t, policy.Publish(f.Jobs(), pol, true, 0))
			start := func(op string) func() int {
				c := child(f, op, "", Request{})
				c.Env = append(c.Env, "R12_BARRIER=1")
				in, e := c.StdinPipe()
				must(t, e)
				out, e := c.StdoutPipe()
				must(t, e)
				must(t, c.Start())
				t.Cleanup(func() {
					if c.ProcessState == nil {
						c.Process.Kill()
						c.Wait()
					}
				})
				var line string
				_, e = fmt.Fscanln(out, &line)
				must(t, e)
				if line != "ready" {
					t.Fatal(line)
				}
				return func() int { fmt.Fprint(in, "x"); in.Close(); c.Wait(); return c.ProcessState.ExitCode() }
			}
			a := start(first)
			b := start(map[string]string{"edit": "revoke", "revoke": "edit"}[first])
			if a() != 0 || b() != 23 {
				t.Fatal("stale writer succeeded")
			}
			p, e := policy.Current(f.Jobs(), refs.Study{ID: "t01", Synthetic: true})
			must(t, e)
			if p.Version != 2 || (len(p.Grants) == 0) != (first == "revoke") {
				t.Fatal(p.Version)
			}
		})
	}
}

func TestTurnProcessRecovery(t *testing.T) {
	bin := commandBin(t, "")
	for _, mode := range []string{"serve", "branch", "recover", "exited", "exited-null"} {
		t.Run(mode, func(t *testing.T) {
			f, p, a, pol := agentSetup(t)
			s := f.Jobs()
			pol.Grants = append(pol.Grants, policy.Grant{ID: "call", Fingerprint: a.Executor, Action: "model_call", Object: policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: "hash"}, ExpiresAt: time.Now().Add(time.Hour)})
			must(t, policy.Publish(s, pol, true, 0))
			must(t, budget.Publish(s, budget.Config{Prices: map[string]int64{"test/model_call": 6}}, true, 0))
			c := child(f, "turn", "reply-synced", Request{})
			if mode == "exited-null" {
				c.Env = append(c.Env, "R12_NULL=1")
			}
			exited(t, c, -1)
			args := []string{"-runs", f.runs, "-workspace", f.work}
			recoverCLI := func() { exited(t, exec.Command(bin, append([]string{"job", "recover"}, args...)...), 0) }
			id := jobs.ID("turn")
			switch mode {
			case "serve":
				cmd := exec.Command(bin, append([]string{"serve"}, args...)...)
				in, e := cmd.StdinPipe()
				must(t, e)
				out, e := cmd.StdoutPipe()
				must(t, e)
				must(t, cmd.Start())
				t.Cleanup(func() {
					if cmd.ProcessState == nil {
						cmd.Process.Kill()
						cmd.Wait()
					}
				})
				line, e := bufio.NewReader(out).ReadBytes('\n')
				must(t, e)
				var h struct{ URL string }
				must(t, json.Unmarshal(line, &h))
				in.Close()
				must(t, cmd.Wait())
				if conn, err := net.DialTimeout("tcp", strings.TrimPrefix(h.URL, "http://"), time.Second); err == nil {
					conn.Close()
					t.Fatal("listening")
				}
			case "branch":
				_, e := f.PreviewRequest("wake", p.ID)
				must(t, e)
			case "recover":
				recoverCLI()
			default:
				exited(t, child(f, "recover", "exited", Request{}), -1)
			}
			j, e := s.Get(id)
			must(t, e)
			if j.Exec != "exited" || j.Outcome != "succeeded" || j.Accepted != "synthetic" {
				t.Fatal(j.Exec)
			}
			recoverCLI()
			recoverCLI()
			j, e = s.Get(id)
			must(t, e)
			if mode == "exited-null" {
				if j.CostState != "unknown" || j.Cost != 0 {
					t.Fatal(j.CostState)
				}
			} else if j.CostState != "settled" || j.Cost != 6 {
				t.Fatal(j.CostState, j.Cost)
			}
			if mode == "serve" {
				raw, _, err := s.Turn(j)
				must(t, err)
				t.Logf("turn %s", raw)
				logJob(t, s, "turn")
			}
			if !bytes.Equal(read(t, f.work+"/sent.json"), encode(id)) {
				t.Fatal("single send marker missing")
			}
			events, e := s.Read(&jobs.Cursor{})
			must(t, e)
			seen := map[string]int{}
			for _, event := range events {
				if event.JobID == id {
					seen[event.Type]++
					if seen[event.Type] > 1 {
						t.Fatal(event.Type)
					}
				}
			}
		})
	}
}

func TestSharedProcessLimit(t *testing.T) {
	bin := commandBin(t, "")
	for _, first := range []string{"local", "agent"} {
		t.Run(first, func(t *testing.T) {
			gate := t.TempDir()
			f := setup(t, "t01", "base", func(src string) {
				patch(t, src, "scripts/pipeline.py", "    clean.clean(args)", fmt.Sprintf("    if args.preview:\n        import time,pathlib\n        d=pathlib.Path(%q)\n        (d/'ready').touch()\n        while not (d/'go').exists(): time.sleep(.02)\n    clean.clean(args)", gate))
			})
			p := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"}))
			s := f.Jobs()
			fp := confirmedAgent(t, s, policy.Executor{Kind: "cli"}).Fingerprint()
			o, e := f.policyObject(&jobs.Job{Binding: jobs.Binding{Kind: "preview", Proposal: p.ID, ContentSHA256: p.ContentSHA256}})
			must(t, e)
			pol := policy.Policy{Study: "t01", Synthetic: jobs.Synthetic, Channels: map[string]policy.Channel{"test": {Fingerprint: fp, Autonomy: "simulate", Egress: "summary"}}, Grants: []policy.Grant{{ID: "view", Action: "preview", Fingerprint: fp, ExpiresAt: time.Now().Add(time.Hour), Object: o}}}
			must(t, policy.Publish(s, pol, true, 0))
			must(t, budget.Publish(s, budget.Config{Studies: map[string]budget.Limits{"t01@synthetic": {Processes: 1}}}, true, 0))
			local := exec.Command(bin, "branch", "preview", "-runs", f.runs, "-workspace", f.work, "-proposal", p.ID)
			agent := child(f, "preview", "", Request{Proposal: p.ID, RequestID: "agent"})
			one, two := local, agent
			if first == "agent" {
				one, two = agent, local
			}
			var diag bytes.Buffer
			one.Stderr = &diag
			one.Stdout = &diag
			must(t, one.Start())
			t.Cleanup(func() {
				os.WriteFile(gate+"/go", nil, 0600)
				if one.ProcessState == nil {
					one.Wait()
				}
			})
			for until := time.Now().Add(45 * time.Second); ; {
				if _, e := os.Stat(gate + "/ready"); e == nil {
					break
				}
				if time.Now().After(until) {
					t.Fatal("preview missing")
				}
				time.Sleep(20 * time.Millisecond)
			}
			if _, e = two.CombinedOutput(); e == nil {
				t.Error("both admitted")
			}
			st, e := budget.Status(s, refs.Study{ID: "t01", Synthetic: true}, "")
			must(t, e)
			if st.Processes != 1 {
				t.Fatal(st)
			}
			must(t, os.WriteFile(gate+"/go", nil, 0600))
			if e = one.Wait(); e != nil {
				t.Fatal(e, diag.String())
			}
			f.reopen(t)
			defer f.Close()
			s = f.Jobs()
			_, e = f.PreviewRequest("after", p.ID)
			must(t, e)
			st, e = budget.Status(s, refs.Study{ID: "t01", Synthetic: true}, "")
			must(t, e)
			if st.Processes != 0 || st.Seconds < 2 {
				t.Fatal(st)
			}
			must(t, budget.Publish(s, budget.Config{Studies: map[string]budget.Limits{"t01@synthetic": {Seconds: st.Seconds + 1}}}, true, 1))
			if _, e = f.PreviewRequest("wall", p.ID); !errors.Is(e, budget.ErrLimit) || !strings.Contains(e.Error(), "牆鐘時間") {
				t.Fatal(e)
			}
		})
	}
}
