//go:build ignore

// Exercise real P04 persistence without an external model or a paid request.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"os"
	"path/filepath"
)

func must(e error) {
	if e != nil {
		panic(e)
	}
}
func hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func main() {
	root := os.Getenv("TMPDIR")
	work := filepath.Join(root, "work")
	d, e := branch.Open(filepath.Join(root, "runs"), work)
	must(e)
	defer d.Close()
	p, e := d.Proposal(os.Args[1])
	must(e)
	if p.CreatedBy != "synthetic-fixture" {
		panic("synthetic only")
	}
	// The product refuses a turn that nobody granted. This store only writes the
	// records of such work, so it carries none of the policy.
	dir, e := os.OpenRoot(work)
	must(e)
	defer dir.Close()
	s := &jobs.Store{Root: dir}
	context, e := json.Marshal(p)
	must(e)
	b := jobs.Binding{RequestID: "synthetic-turn", Kind: "model_turn", TaskID: "synthetic", StepKey: "turn", OriginStep: jobs.ID("synthetic-turn"), Executor: hash([]byte("synthetic local")), ContextID: p.ID, ContextSHA256: hash(context), Args: context}
	parent, e := s.ExecuteExternal(b, func(j *jobs.Job) error {
		must(s.Accept(j.ID, "synthetic-local"))
		return s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"})
	})
	must(e)
	args, e := json.Marshal(map[string]string{"proposal": p.ID})
	must(e)
	tool, e := s.BlockRun(jobs.Binding{RequestID: "synthetic-tool", Kind: "tool_call", TaskID: b.TaskID, Parent: parent.ID, StepKey: "tool", OriginStep: jobs.ID("synthetic-tool"), Executor: b.Executor, Proposal: p.ID, ContentSHA256: p.ContentSHA256, Tool: "request_run", CallID: "call", ArgumentsSHA256: hash(args), Args: args}, []string{"run_authorization", "tool_grant"})
	must(e)
	b.RequestID = "synthetic-budget"
	b.StepKey = "budget"
	b.OriginStep = jobs.ID(b.RequestID)
	s.Reserve = func(*jobs.Job) error { return jobs.ErrBudget }
	budget, e := s.Dispatch(b)
	must(e)
	s.Reserve = nil
	b.RequestID = "synthetic-heartbeat"
	b.StepKey = "heartbeat"
	b.OriginStep = jobs.ID(b.RequestID)
	b.TaskID = "heartbeat"
	beat, e := s.ExecuteExternal(b, func(j *jobs.Job) error {
		must(s.Accept(j.ID, "synthetic-heartbeat"))
		return s.Locked(func() error { return s.Emit("heartbeat", j.TaskID, j.ID, nil) })
	})
	must(e)
	must(json.NewEncoder(os.Stdout).Encode([]string{tool.ID, budget.ID, beat.ID}))
}
