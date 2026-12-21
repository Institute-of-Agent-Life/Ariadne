//go:build ignore

// Synthetic P09 probe. Record offline turns through the actual P04 store.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

type input struct {
	Task    jobs.Task
	Message string
	Turns   []struct {
		Actor    string
		Provider string
		Tokens   int64
	}
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func main() {
	root, err := os.OpenRoot(os.Args[1])
	must(err)
	defer root.Close()
	store := jobs.Store{Root: root}
	var inputs []input
	must(json.NewDecoder(os.Stdin).Decode(&inputs))
	for _, in := range inputs {
		var ids []string
		for _, turn := range in.Turns {
			step := in.Message + "/" + turn.Actor
			b := jobs.Binding{
				RequestID: in.Message + "-" + turn.Actor, TaskID: in.Task.ID, Kind: "model_turn",
				StepKey: step, OriginStep: step, Executor: turn.Actor, ContextID: in.Message,
				ContextSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(in.Task.Goal))),
			}
			must(store.Locked(func() error {
				job, _, err := store.Begin(b, in.Task, "", 0, nil)
				if err == nil {
					ids = append(ids, job.ID)
				}
				return err
			}))
		}
		for i, id := range ids {
			must(store.Accept(id, in.Turns[i].Provider))
		}
		for i, id := range ids {
			must(store.FinishExternal(id, jobs.Receipt{Outcome: "succeeded"}))
			must(store.Settle(id, "tokens", in.Turns[i].Tokens))
		}
	}
	if len(os.Args) == 3 && os.Args[2] == "history" {
		history(&store, inputs[0])
	}
}

// Exercise recovery through Store without calling any executor.
func history(store *jobs.Store, in input) {
	begin := func(b jobs.Binding) string {
		b.TaskID, b.StepKey, b.Executor = in.Task.ID, b.RequestID, "offline"
		if b.OriginStep == "" {
			b.OriginStep = b.StepKey
		}
		var job *jobs.Job
		must(store.Locked(func() error {
			var err error
			job, _, err = store.Begin(b, in.Task, "", 0, nil)
			return err
		}))
		return job.ID
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("synthetic")))
	parent := begin(jobs.Binding{RequestID: "past-turn", Kind: "model_turn",
		ContextID: "past-context", ContextSHA256: digest})
	must(store.Accept(parent, "offline-turn"))
	must(store.Lost(parent))
	must(store.Resolve(parent, jobs.Resolution{Outcome: "succeeded", ExitEvidence: "synthetic"}))
	child := begin(jobs.Binding{RequestID: "past-tool", Kind: "tool_call", Parent: parent,
		Tool: "suggest", ArgumentsSHA256: digest, CallID: "past-call"})
	must(store.Accept(child, "offline-tool"))
	must(store.FinishExternal(child, jobs.Receipt{Outcome: "succeeded"}))
	prior := begin(jobs.Binding{RequestID: "past-lost", Kind: "yuki",
		Yuki: &jobs.YukiBinding{Origin: "synthetic", Operation: "offline", PayloadHash: digest}})
	must(store.Lost(prior))
	must(store.Resolve(prior, jobs.Resolution{Outcome: "abandoned", NotFound: true}))
	id := begin(jobs.Binding{RequestID: "past-retry", OriginStep: "past-lost", Continues: prior,
		Kind: "model_turn", ContextID: "retry-context", ContextSHA256: digest})
	must(store.Accept(id, "offline-retry"))
	must(store.FinishExternal(id, jobs.Receipt{Outcome: "succeeded"}))
}
