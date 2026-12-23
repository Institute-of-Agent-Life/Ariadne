package yuki

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/yuki/yukitest"
)

// Every script hash is computed twice, by the client and by the test service.
func TestScriptHashes(t *testing.T) {
	files, e := os.ReadDir(scripts)
	must(t, e)
	if len(files) != 18 {
		t.Fatal(len(files))
	}
	for _, f := range files {
		s := yukitest.Load(t, scripts, strings.TrimSuffix(f.Name(), ".json"))
		operation, target, body := s.Submitted(t)
		raw, e := json.Marshal(map[string]any{"text": body.Text, "attachments": body.Attachments})
		must(t, e)
		got, e := PayloadHash(operation, target, raw)
		must(t, e)
		if got != s.PayloadHash || yukitest.Hash(operation, target, body.Text, body.Attachments) != got {
			t.Errorf("%s: %s, want %s", f.Name(), got, s.PayloadHash)
		}
	}
}

func TestCanonicalAndIDs(t *testing.T) {
	// The expected line is what Python's json.dumps writes for this value.
	got, e := canonical([]byte(`{"b":[1,true,null,"<&>\u007f\n\b/"],"a":"\ud83d\ude00é"}`))
	must(t, e)
	if want := `{"a":"\ud83d\ude00\u00e9","b":[1,true,null,"<&>\u007f\n\b/"]}`; string(got) != want {
		t.Fatalf("%s\n%s", got, want)
	}
	for _, bad := range []string{`{"a":1.5}`, `{"a":1,"a":2}`, `{`} {
		if _, e := canonical([]byte(bad)); !errors.Is(e, jobs.ErrUnverified) {
			t.Error(bad, e)
		}
	}
	dns := [16]byte{0x6b, 0xa7, 0xb8, 0x10, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}
	if got := uuid5(dns, "python.org"); got != "886313e1-3b8a-5372-9b90-0c9aee199e5d" {
		t.Fatal(got)
	}
	ids := map[string]bool{RequestID("job-a"): true, RequestID("job-b"): true, CancelID("job-a", "w1", 1, "one"): true, CancelID("job-a", "w1", 2, "one"): true, CancelID("job-a", "w2", 1, "one"): true, CancelID("job-b", "w1", 1, "one"): true, CancelID("job-a", "w1", 1, "two"): true}
	if len(ids) != 7 || RequestID("job-a") != RequestID("job-a") {
		t.Fatal(ids)
	}
}

type result struct {
	exec, outcome, reason, seen string
	execution, artifacts        string
	works                       string
	cancels                     map[string]int
	posts, left                 int
	stop                        bool
}

func TestScripts(t *testing.T) {
	want := map[string]result{
		"replay":                 {exec: "exited", outcome: "succeeded", execution: "present", artifacts: "present", works: "w1@2", posts: 2},
		"request_conflict":       {exec: "exited", outcome: "failed", reason: "reply_without_work", posts: 2},
		"instance_changed":       {exec: "exited", outcome: "failed", reason: "reply_without_work", posts: 2},
		"origin_changed":         {exec: "unverified", seen: "origin_mismatch", posts: 1, left: 1},
		"accepted_no_work":       {exec: "exited", outcome: "failed", reason: "reply_without_work", posts: 1},
		"silent":                 {exec: "exited", outcome: "failed", reason: "silent", posts: 1},
		"failed_no_work":         {exec: "exited", outcome: "failed", reason: "turn_failed", posts: 1},
		"late_roots":             {exec: "started", works: "w1@1 w2@1", posts: 1},
		"adopted_cancel":         {exec: "started", posts: 1, stop: true},
		"operation_forbidden":    {exec: "unverified", seen: "artifact_absent operation_forbidden", works: "w1@2", posts: 1},
		"operation_missing":      {exec: "unverified", seen: "artifact_absent operation_missing", works: "w1@2", posts: 1},
		"instance_mismatch":      {exec: "unverified", seen: "instance_mismatch", artifacts: "present", works: "w1@2", posts: 1},
		"input_version_mismatch": {exec: "unverified", seen: "input_version_mismatch", artifacts: "present", works: "w1@2", posts: 1},
		"version_conflict":       {exec: "started", works: "w1@1", cancels: map[string]int{"w1": 1}, posts: 2, stop: true},
		"artifact_missing":       {exec: "unverified", seen: "artifact_missing", execution: "present", works: "w1@2", posts: 1},
		"artifact_mismatch":      {exec: "unverified", seen: "artifact_mismatch", execution: "present", works: "w1@2", posts: 1},
		"disconnect":             {exec: "exited", outcome: "failed", reason: "reply_without_work", posts: 1},
		"late_event":             {exec: "started", works: "w1@1", posts: 1},
	}
	if len(want) != 18 {
		t.Fatal(len(want))
	}
	for name, w := range want {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l, script, player := playing(t, name)
			ctx := context.Background()
			id := jobs.ID(l.request.ID)
			l.fault = func(at string) {
				if at != "accepted" {
					return
				}
				y := *l.job().Yuki
				switch name {
				case "replay":
					r, e := l.Client.submit(ctx, RequestID(id), &y)
					if e != nil || !r.replay {
						t.Error("the same submission was not recognised", r, e)
					}
				case "request_conflict", "instance_changed":
					if name == "instance_changed" {
						y.AgentTarget = json.RawMessage(`{"device_id":"device-1","instance_id":"instance-2","input_version":"v1"}`)
					} else {
						y.Payload = json.RawMessage(`{"attachments":[],"text":"改过的合成请求"}`)
						y.PayloadHash, _ = PayloadHash(y.Operation, y.Target, y.Payload)
					}
					if _, e := l.Client.submit(ctx, RequestID(id), &y); !refused(e, "request_conflict") {
						t.Error("a changed submission was not refused", e)
					}
				case "origin_changed":
					// The researcher points the same entry at another service.
					ch := l.channel
					ch.Origin = player.Origins["https://two.invalid"].URL
					next := l.reopen(ch)
					x, e := next.Client.Connect(ctx)
					must(t, e)
					if x.Executor.Fingerprint() == l.request.Access.Recipient {
						t.Error("the other service inherits the identity")
					}
					_, e = next.Follow(ctx, id)
					must(t, e)
				}
				if script.CancelRequested {
					must(t, l.Store.Stop("enough", "task", id))
				}
			}
			if _, e := l.Delegate(ctx, l.request); e != nil && !errors.Is(e, errPaused) {
				t.Fatal(e)
			}
			if name == "late_event" {
				hints, e := l.Hints(ctx, id)
				must(t, e)
				if len(hints) != 1 || hints[0].ID != "unrelated" {
					t.Error("repeated revision not merged", hints)
				}
			}
			j, state := l.job(), l.state()
			if state.Observation == nil {
				t.Fatal("the original request was never read", j.Exec, j.Outcome)
			}
			got := result{exec: j.Exec, outcome: j.Outcome, seen: l.reasons(), stop: j.StopRequested, left: player.Left(), cancels: player.Main().Cancels()}
			if j.Receipt != nil {
				got.reason = j.Receipt.Reason
			}
			var works []string
			for _, x := range state.Observation.Works {
				works = append(works, x.ID+"@"+string(rune('0'+x.Revision)))
			}
			got.works = strings.Join(works, " ")
			got.execution, got.artifacts = state.Observation.Execution, state.Observation.Artifacts
			for _, s := range player.Origins {
				got.posts += s.Count("POST", "/")
			}
			if w.execution == "" {
				w.execution = "missing"
			}
			if w.artifacts == "" {
				w.artifacts = "missing"
			}
			if w.cancels == nil {
				w.cancels = map[string]int{}
			}
			t.Logf("%+v", got)
			same := maps.Equal(got.cancels, w.cancels)
			got.cancels, w.cancels = nil, nil
			if !same || !equal(got, w) {
				t.Errorf("want %+v", w)
			}
			if j.Exec == "unverified" && j.Evidence["execution"] != "missing" {
				t.Error("execution claimed without evidence")
			}
			if j.Exec == "exited" && (j.Evidence["execution"] != got.execution || j.Evidence["artifacts"] != got.artifacts) {
				t.Error("the job claims other evidence than was read", j.Evidence)
			}
			if j.Accepted != RequestID(id) {
				t.Error("acceptance is not filed under the request id", j.Accepted)
			}
			if j.Exec == "exited" && j.CostState != "unknown" || j.Exec == "unverified" && j.CostState != "unknown" || j.Exec == "started" && j.CostState != "committed" {
				t.Error("missing usage counted as no cost", j.CostState)
			}
			if name == "version_conflict" {
				c := state.Cancels
				if len(c) != 1 || c[0].State != "version_conflict" || c[0].Latest == nil || c[0].Latest.Revision != 2 {
					t.Error("the new revision is not reported", c)
				}
			}
			l.sound()
		})
	}
}

func equal(a, b result) bool {
	a.cancels, b.cancels = nil, nil
	return a.exec == b.exec && a.outcome == b.outcome && a.reason == b.reason && a.seen == b.seen && a.execution == b.execution && a.artifacts == b.artifacts &&
		a.works == b.works && a.posts == b.posts && a.left == b.left && a.stop == b.stop
}

// The test service itself must refuse what a script does not list.
func TestServiceConflicts(t *testing.T) {
	svc := yukitest.Serve(t, synthetic, "synthetic-entry")
	c, e := Open(channelTo(svc.URL))
	must(t, e)
	raw := json.RawMessage(`{"attachments":[],"text":"a"}`)
	hash, e := PayloadHash("message", "", raw)
	must(t, e)
	y := jobs.YukiBinding{Operation: "message", Payload: raw, PayloadHash: hash, AgentTarget: json.RawMessage(`{"device_id":"d","instance_id":"i","input_version":"v"}`)}
	for i := range 10 {
		r, e := c.submit(t.Context(), RequestID("job-x"), &y)
		if e != nil || r.replay != (i > 0) {
			t.Fatal(i, r, e)
		}
	}
	if list, repeats := svc.Accepted(); len(list) != 1 || repeats != 9 {
		t.Fatal(len(list), repeats)
	}
	other := y
	other.AgentTarget = json.RawMessage(`{"device_id":"d","instance_id":"other","input_version":"v"}`)
	if _, e := c.submit(t.Context(), RequestID("job-x"), &other); status(e) != http.StatusConflict {
		t.Fatal(e)
	}
	if !slices.Equal([]int{svc.Count("POST", "/")}, []int{11}) {
		t.Fatal(svc.Count("POST", "/"))
	}
}
