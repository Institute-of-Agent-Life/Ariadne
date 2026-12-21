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
}
