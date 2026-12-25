package branch

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Only the test executable has these entry points. Normal subcommands,
// including supervise, still run through the installed command protocol.
const driver = `
func init(){
 if len(os.Args)<2||os.Args[1]!="test-policy"{return}
 d,e:=branch.Open(os.Args[2],os.Args[3]);if e!=nil{panic(e)}
 s:=d.Jobs();study,e:=policy.Object{Study:"t01",Synthetic:jobs.Synthetic}.Owner("");if e!=nil{panic(e)}
 p,e:=policy.Current(s,study);if e!=nil{panic(e)}
 id:=os.Args[4];a:=branch.Agent{Executor:p.Channels["test"].Fingerprint,PolicyVersion:p.Version,GrantIDs:[]string{"view","execute"}}
 fmt.Println("ready")
 if _,e=io.ReadFull(os.Stdin,make([]byte,1));e!=nil{panic(e)}
 switch id{
 case "revoke":p.Grants=nil;e=policy.Publish(s,p,true,p.Version)
 case "cost-one","cost-two":
 obj:=p.Grants[0].Object
 policy.Attach(s,func(*jobs.Job)(policy.Object,error){return obj,nil})
 b:=jobs.Binding{RequestID:id,Kind:"model_turn",TaskID:id,StepKey:id,OriginStep:id,Executor:a.Executor,PolicyVersion:1,GrantIDs:[]string{"call"},ContextID:"synthetic",ContextSHA256:obj.BaseRunSHA256}
 _,e=s.ExecuteExternal(b,func(j *jobs.Job)error{
 if err:=s.Accept(j.ID,"fake");err!=nil{return err}
 if err:=s.FinishExternal(j.ID,jobs.Receipt{Outcome:"succeeded"});err!=nil{return err}
 return s.Settle(j.ID,"fake",6)
 })
 default:_,e=d.AgentPreview(a,id,os.Args[5])
 }
 d.Close()
 if e!=nil{fmt.Println(e);os.Exit(2)}
 fmt.Println("success");os.Exit(0)
}
`

func commandBin(t *testing.T, code string) string {
	t.Helper()
	exe, e := os.Executable()
	must(t, e)
	dir, e := os.MkdirTemp(filepath.Dir(exe), "agent-")
	must(t, e)
	t.Cleanup(func() { os.RemoveAll(dir) })
	bin := dir + "/ariadne"
	args := []string{"build", "-o", bin}
	if code != "" {
		src, e := filepath.Abs("../../cmd/ariadne/job.go")
		must(t, e)
		patched := dir + "/job.go"
		must(t, os.WriteFile(patched, append(read(t, src), code...), 0600))
		save(t, dir+"/overlay.json", map[string]any{"Replace": map[string]string{src: patched}})
		args = append(args, "-overlay", dir+"/overlay.json")
	}
	cmd := exec.Command("go", append(args, "../../cmd/ariadne")...)
	cmd.Env = append(os.Environ(), "GOTMPDIR="+dir)
	if data, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("build %s %v", data, e)
	}
	return bin
}

func TestPolicyProcesses(t *testing.T) {
	bin := commandBin(t, driver)
	for _, kind := range []string{"concurrent", "cost", "revocation", "issued"} {
		t.Run(kind, func(t *testing.T) {
			f, p, a, pol := agentSetup(t)
			cfg := budget.Config{Studies: map[string]budget.Limits{"t01@synthetic": {Seconds: pol.Grants[0].Object.WallSeconds}}}
			if kind == "cost" {
				g := pol.Grants[0]
				g.ID = "call"
				g.Action = "model_call"
				pol.Grants = append(pol.Grants, g)
				cfg.Studies["t01@synthetic"] = budget.Limits{Cost: 10}
				cfg.Prices = map[string]int64{"test/model_call": 6}
			}
			must(t, policy.Publish(f.Jobs(), pol, true, 0))
			must(t, budget.Publish(f.Jobs(), cfg, true, 0))
			start := func(id string, gate *os.File) func() bool {
				cmd := exec.Command(bin, "test-policy", f.runs, f.work, id, p.ID)
				cmd.Stdin = gate
				var diag bytes.Buffer
				cmd.Stderr = &diag
				pipe, e := cmd.StdoutPipe()
				must(t, e)
				must(t, cmd.Start())
				t.Cleanup(func() {
					if cmd.ProcessState == nil {
						cmd.Process.Kill()
						cmd.Wait()
					}
				})
				reader := bufio.NewReader(pipe)
				line, e := reader.ReadString('\n')
				if e != nil || line != "ready\n" {
					t.Fatal(e, line)
				}
				return func() bool {
					b, e := io.ReadAll(reader)
					must(t, e)
					e = cmd.Wait()
					t.Logf("process=%d request=%s exit=%d %s %s", cmd.Process.Pid, id, cmd.ProcessState.ExitCode(), bytes.TrimSpace(b), diag.String())
					if cmd.ProcessState == nil || syscall.Kill(cmd.Process.Pid, 0) != syscall.ESRCH {
						t.Fatal("child not reaped")
					}
					if e != nil && cmd.ProcessState.ExitCode() != 2 {
						t.Fatal(e)
					}
					return e == nil
				}
			}
			rd, wr, e := os.Pipe()
			must(t, e)
			defer rd.Close()
			defer wr.Close()
			if kind == "issued" {
				f.interrupt = func(point string) error {
					if point != "run-lock" {
						return nil
					}
					revoke := start("revoke", rd)
					_, e = wr.Write([]byte("1"))
					must(t, e)
					if !revoke() {
						return fmt.Errorf("revocation failed")
					}
					return nil
				}
				_, e = f.AgentPreview(a, "issued", p.ID)
				denied(t, e)
				j, e := f.Jobs().Get(jobs.ID("issued"))
				must(t, e)
				if j.Exec != "abandoned" || !j.StopRequested {
					t.Fatal(j)
				}
				noDebit(t, f, "issued")
				t.Log("revoked intent", j.Exec, j.StopRequested)
				return
			}
			if kind == "cost" {
				first, second := start("cost-one", rd), start("cost-two", rd)
				_, e = wr.Write([]byte("12"))
				must(t, e)
				if first() == second() {
					t.Fatal("expected a single paid call")
				}
				stat, e := budget.Status(f.Jobs(), refs.Study{ID: "t01", Synthetic: true}, "test")
				must(t, e)
				if stat.Consumed != 6 || stat.Count != 1 {
					t.Fatal(stat)
				}
				t.Logf("two synthetic calls 6+6 limit 10 consumed=%d", stat.Consumed)
				return
			}
			first := start("race-one", rd)
			if kind == "revocation" {
				r, w, e := os.Pipe()
				must(t, e)
				defer r.Close()
				defer w.Close()
				revoke := start("revoke", r)
				_, e = w.Write([]byte("1"))
				must(t, e)
				if !revoke() {
					t.Fatal("revocation failed")
				}
				_, e = wr.Write([]byte("1"))
				must(t, e)
				if first() {
					t.Fatal("revoked request launched")
				}
				agentEvidence(t, f, "race-one", a, true)
			} else {
				second := start("race-two", rd)
				_, e = wr.Write([]byte("12"))
				must(t, e)
				x, y := first(), second()
				if x == y {
					t.Fatal("expected one success", x, y)
				}
				agentEvidence(t, f, "race-one", a, !x)
				agentEvidence(t, f, "race-two", a, !y)
			}
		})
	}
}

func TestResearcherPolicy(t *testing.T) {
	f, p, _, pol := agentSetup(t)
	pol.Grants = nil
	for i := range 3 {
		must(t, policy.Publish(f.Jobs(), pol, true, i))
	}
	current, e := policy.Current(f.Jobs(), refs.Study{ID: "t01", Synthetic: true})
	must(t, e)
	if current.Version != 3 {
		t.Fatal(current.Version)
	}
	bin := commandBin(t, "")
	cli := func(dst any, op string, extra ...string) {
		cmd := exec.Command(bin, append([]string{"branch", op, "-workspace", f.work, "-runs", f.runs, "-proposal", p.ID}, extra...)...)
		out, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("%v %s", e, out)
		}
		must(t, json.Unmarshal(out, dst))
	}
	local := Agent{Executor: sum([]byte("ariadne-local")), GrantIDs: []string{}}
	var v Preview
	cli(&v, "preview")
	t.Logf("CLI preview version=%d status=%s", v.Version, v.Status)
	names, e := list(f.Dispatcher.work, "requests")
	must(t, e)
	if len(names) != 1 {
		t.Fatal(names)
	}
	agentEvidence(t, f, strings.TrimSuffix(names[0], ".json"), local, false)
	auth, e := f.Authorize("test", "", []Item{{Proposal: p.ID, Version: v.Version}}, 1)
	must(t, e)
	var first Result
	for i := 0; i < 2; i++ {
		var r Result
		cli(&r, "run", "-authorization", auth.ID, "-request-id", "local-run", "-by", "test")
		t.Logf("CLI run %s %s", r.Run, r.Status)
		if i > 0 && first != r {
			t.Fatal("changed")
		}
		first = r
	}
	agentEvidence(t, f, "local-run", local, false)
	slots, e := list(f.Dispatcher.work, fmt.Sprintf("authorizations/%s/uses/0", auth.ID))
	must(t, e)
	if len(slots) != 1 {
		t.Fatal(slots)
	}
	for range 2 {
		w, e := f.PreviewRequest("replayed", p.ID)
		must(t, e)
		if w.Version != 2 {
			t.Fatal(w.Version)
		}
		t.Log("PreviewRequest", w.Version)
	}
	agentEvidence(t, f, "replayed", local, false)
}

func checkGone(t *testing.T, f *fixture, id string) {
	data := read(t, f.work+"/jobs/"+id+"/stages.jsonl")
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var stage jobs.Stage
		must(t, json.Unmarshal(line, &stage))
		if stage.PGID <= 1 {
			t.Fatal(stage)
		}
		for until := time.Now().Add(2 * time.Second); syscall.Kill(-stage.PGID, 0) != syscall.ESRCH; {
			if time.Now().After(until) {
				t.Fatal("live group", stage)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}
