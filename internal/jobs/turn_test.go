package jobs

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRecoverTurn(t *testing.T) {
	for _, kind := range []string{"intent", "started", "null", "exited", "digest", "different", "missing", "half", "object", "string", "fraction", "negative", "absent"} {
		t.Run(kind, func(t *testing.T) {
			s := setup(t)
			j, e := s.Dispatch(Binding{Kind: "model_turn", RequestID: "r", TaskID: "task", StepKey: "s", OriginStep: "o", ContextID: "ctx", ContextSHA256: "hash"})
			must(t, e)
			if kind != "intent" {
				must(t, s.Accept(j.ID, "provider"))
			}
			data := `{"schema":"ariadne.turn/v1","job_id":"ID","task_id":"task","request_id":"r","context_id":"ctx","context_sha256":"hash","channel":"c","model":{"requested":"a","reported":"a"},"response":{"text":"ok","tool_calls":[]},"usage":8,"provider_request_id":"provider","at":"2026-01-01T00:00:00Z","redacted":[{"reason":"text","count":1}]}`
			data = strings.Replace(data, "ID", j.ID, 1)
			switch kind {
			case "half":
				data = data[:50]
			case "different":
				data = strings.Replace(data, "provider\"", "different\"", 1)
			case "absent":
				data = strings.Replace(data, `"usage":8,`, "", 1)
			}
			if v, ok := map[string]string{"null": "null", "object": "{}", "string": `"1"`, "fraction": "1.5", "negative": "-1"}[kind]; ok {
				data = strings.Replace(data, `"usage":8`, `"usage":`+v, 1)
			}
			dir := "tasks/task/turns/"
			path := dir + j.ID + ".json"
			must(t, s.Root.MkdirAll(dir, 0700))
			if kind != "missing" {
				must(t, s.Root.WriteFile(path, []byte(data), 0600))
			}
			hash := sum([]byte(data))
			if kind == "exited" || kind == "digest" {
				if kind == "digest" {
					hash = sum(nil)
				}
				must(t, s.FinishExternal(j.ID, Receipt{Outcome: "succeeded", ReplySHA256: hash}))
			}
			for range 2 {
				must(t, s.Recover())
			}
			j, e = s.Get(j.ID)
			must(t, e)
			t.Log(kind, j.Exec, j.CostState, j.Cost)
			switch kind {
			case "intent", "started", "exited", "null", "digest":
				if j.Outcome != "succeeded" || j.Accepted != "provider" || j.Receipt.ReplySHA256 != hash {
					t.Fatal("reply not recovered")
				}
				if kind == "null" || kind == "digest" {
					if j.CostState != "unknown" {
						t.Fatal(j.CostState)
					}
					if kind == "null" {
						for range 2 {
							must(t, s.Settle(j.ID, "provider", 8))
						}
					}
				} else if j.Cost != 8 || j.CostState != "settled" {
					t.Fatal("charge missing")
				}
			default:
				if j.Exec != "unverified" {
					t.Fatal("unverified expected")
				}
			}
			if kind != "missing" {
				b, e := s.Root.ReadFile(path)
				must(t, e)
				if string(b) != data {
					t.Fatal("mutated")
				}
			}
			events, e := s.Read(&Cursor{})
			must(t, e)
			counts := map[string]int{}
			for _, ev := range events {
				if ev.JobID == j.ID {
					counts[ev.Type]++
					if !json.Valid(ev.Data) {
						t.Fatal(ev.Type)
					}
				}
			}
			if counts["settled"] > 1 || counts["started"] > 1 || counts["exited"] > 1 {
				t.Fatal(counts)
			}
		})
	}
}
