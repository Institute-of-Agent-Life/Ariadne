//go:build ignore

// Real P04 registration and interrupted dispatch, with synthetic P14 request keys.
package main

import (
	"crypto/sha256"
	"fmt"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"os"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func main() {
	if os.Args[1] == "sweep" {
		d, err := branch.Open(os.Args[2], os.Args[3])
		must(err)
		defer d.Close()
		// The unsupported lever stops publication after the HTTP index is durable.
		if _, err := d.CreateSweepRequest(os.Args[4], os.Args[5], "dedupe", "unit"); err == nil {
			panic("unexpected publication")
		}
		return
	}
	for i, name := range os.Args[1:] {
		root, err := os.OpenRoot(name)
		must(err)
		voided := map[string]int{}
		store := jobs.Store{Root: root, Void: func(j *jobs.Job) error {
			voided[j.ID]++
			return nil
		}}
		for _, study := range []string{"甲", "丁", "乙"} {
			if study == "丁" {
				if i != 0 {
					must(store.Task(jobs.Task{ID: "ding", Study: study, Synthetic: jobs.Synthetic, Goal: "合成"}))
				}
				continue
			}
			key := fmt.Sprintf("s%x", sha256.Sum256([]byte(study+"\x00req")))[:41]
			t := jobs.Task{ID: "task-" + key, Study: study, Synthetic: jobs.Synthetic, Goal: "合成"}
			b := jobs.Binding{RequestID: key, Kind: "run", TaskID: t.ID, StepKey: key, OriginStep: key}
			must(store.Locked(func() error {
				job, _, err := store.Begin(b, t, "", 1, nil)
				if err == nil && job.ID != jobs.ID(key) {
					panic("job binding")
				}
				return err
			}))
		}
		must(store.Recover())
		must(store.Recover())
		if len(voided) != 2 {
			panic("two studies expected")
		}
		for id, n := range voided {
			job, err := store.Get(id)
			must(err)
			if n != 1 || job.Exec != "abandoned" || job.CostState != "settled" {
				panic("void/recover")
			}
		}
		must(root.Close())
	}
}
