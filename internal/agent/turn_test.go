package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

func (f *fixture) commitment(id string) budget.Commitment {
	f.t.Helper()
	var c budget.Commitment
	must(f.t, json.Unmarshal(read(f.t, f.work+"/jobs/"+id+"/commitment.json"), &c))
	return c
}

// What was composed for one study is not sent for the other one with the same id, also
// if the policy of that one allows the same. A receipt from before the kind was recorded
// is of the study that its run says.
func TestTurnOfOtherStudy(t *testing.T) {
	t.Parallel()
	for name, sent := range map[string]int{"receipt": 0, "task": 0, "unsaid": 1} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			q := f.request("mixed", "model/normal.json")
			for _, f.real = range []bool{true, false} {
				f.permit("summary", actions, q.Settings)
			}
			f.trust(q.Settings)
			q.Limits.Turns = 1
			id := f.start(q)
			f.at("external-delivered", 1, func() {
				at := f.show(id).Turns[0].Egress
				files, other := []string{"egress/" + at + ".json", "egress/requests/" + at + ".json"}, `,"synthetic":false`
				switch name {
				case "task":
					files = []string{"tasks/" + id + "/task.json"}
				case "unsaid":
					other = ""
				}
				for _, file := range files {
					raw := read(t, f.work+"/"+file)
					next := bytes.Replace(raw, []byte(`,"synthetic":true`), []byte(other), 1)
					if bytes.Equal(raw, next) {
						t.Error(file, "does not say the kind")
					}
					must(t, os.WriteFile(f.work+"/"+file, next, 0600))
				}
			})
			if _, e := f.Advance(t.Context(), id); f.sent() != sent || sent == 1 && e != nil {
				t.Error(f.sent(), e)
			}
		})
	}
}

// Rule 1: a send that may have happened is never repeated and keeps its money.
func TestLostReply(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.request("lost", "model/lost_reply.json")
	id := f.task(q.RequestID, "model/lost_reply.json")
	q.Copy = f.copied(id)
	st := f.advance(id, "unverified", "")
	if f.sent() != 2 {
		t.Fatal(f.sent())
	}
	for range 2 {
		f.open()
		again, e := f.Create(q)
		must(t, e)
		if again != id {
			t.Fatal(again, id)
		}
		_, e = f.AddInput(id, "later", "请继续。")
		must(t, e)
		if again := f.advance(id, "unverified", ""); again.Job != st.Job {
			t.Fatal(again)
		}
	}
	turns := 0
	for _, x := range f.events("registered") {
		if f.job(x.JobID).Kind == "model_turn" {
			turns++
		}
	}
	c := f.commitment(st.Job)
	if f.sent() != 2 || turns != 2 || c.Amount != 1000 || c.State == budget.Settled || f.job(st.Job).CostState == "settled" || f.show(id).Usage.Held != 1000 {
		t.Fatal(f.sent(), turns, string(encode(c)))
	}
}

// Rule 2: a reply without usage is kept, and late usage counts once.
func TestUnknownUsage(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.request("usage", "model/usage_unknown.json")
	q.Goal, q.Limits.Turns = "核对用量。", 1
	f.permit("summary", actions, q.Settings)
	f.trust(q.Settings)
	id := f.start(q)
	f.advance(id, "limit", "")
	turn := f.show(id).Turns[0]
	if turn.Outcome != "succeeded" || turn.CostState != "unknown" || turn.Usage != nil || turn.Reply == "" || f.commitment(turn.JobID).State == budget.Settled || f.show(id).Usage.Held != 1000 {
		t.Fatal(string(encode(turn)))
	}
	f.open()
	for range 2 {
		must(t, f.s.Settle(turn.JobID, "synthetic-usage_unknown-1", 77))
	}
	if j := f.job(turn.JobID); j.CostState != "settled" || j.Cost != 77 {
		t.Fatal(string(encode(j)))
	}
	if v := f.show(id); v.Usage.Settled != 77 || v.Usage.Held != 0 {
		t.Fatal(string(encode(v.Usage)))
	}
}

// The name that a provider gives a request can contain a record key by chance.
// The reply was paid for, so it is kept, under a name that shows no key.
func TestKeyInRequestName(t *testing.T) {
	t.Parallel()
	f := setup(t)
	name := "req-0050" + record + "f0d8"
	kept := ""
	f.edit = func(n int, r *model.Response) { r.RequestID = fmt.Sprint(name, "-", n) }
	id := f.task("named", "model/normal.json")
	st := f.advance(id, "waiting", "authorization")
	turns := f.show(id).Turns
	seen := map[string]bool{}
	for _, x := range turns {
		j := f.job(x.JobID)
		if x.Outcome != "succeeded" || x.Reply == "" || x.CostState != "settled" || !strings.HasPrefix(j.Accepted, "hidden-") || seen[j.Accepted] {
			t.Fatal(st, string(encode(x)), j.Accepted)
		}
		seen[j.Accepted] = true
		kept = j.Accepted
	}
	if got := f.everywhere(name); kept == "" || len(got) != 0 {
		t.Fatal(kept, got)
	}

	// A request that the provider turned down is known to have ended as well.
	f.Provider = func(q model.Settings) (model.Provider, error) {
		p, e := f.provider(q)
		return turnedDown{p, name}, e
	}
	q := f.request("down", "model/normal.json")
	j := f.job(f.advance(f.start(q), "failed", "").Job)
	if j.Exec != "exited" || j.Receipt.Reason != "provider_status_429" || !strings.HasPrefix(j.Accepted, "hidden-") || len(f.everywhere(name)) != 0 {
		t.Fatal(string(encode(j)))
	}
}

type turnedDown struct {
	model.Provider
	name string
}

func (p turnedDown) Send(context.Context, model.Request) (model.Response, error) {
	return model.Response{}, &model.StatusError{Code: 429, RequestID: p.name}
}

// Rule 3: a missing or different model name makes the identity unknown.
func TestReportedModel(t *testing.T) {
	t.Parallel()
	for name, reported := range map[string]string{"missing": "", "different": "other-model"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			q := f.request("reported", "model/normal.json")
			f.edit = func(_ int, r *model.Response) { r.Model = reported }
			id := f.task(q.RequestID, "model/normal.json")
			f.advance(id, "blocked", "")
			v := f.show(id)
			a, e := loadAccess(f.s, "one", v.Spec.Executor)
			must(t, e)
			want := map[string]string{"": "unknown", "other-model": "other-model"}[reported]
			if f.sent() != 1 || v.Turns[0].Reported != want || a.Identity.Executor.Model.Name != "unknown" || a.SamplePassed.Passed {
				t.Fatal(f.sent(), string(encode(v.Turns)), string(encode(a)))
			}
			if got := v.Turns[0].Calls[0]; got.Outcome != "blocked" || got.Reason != "identity" {
				t.Fatal(string(encode(got)))
			}
			last := v.Turns[len(v.Turns)-1]
			if last.Outcome != "blocked" || f.job(last.JobID).Accepted != "" {
				t.Fatal(string(encode(last)))
			}
			if _, e := os.Stat(f.work + "/jobs/" + last.JobID + "/commitment.json"); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("a blocked turn holds money", e)
			}
			if _, e := f.Create(f.request("next", "model/normal.json")); !errors.Is(e, ErrAccess) {
				t.Fatal(e)
			}
		})
	}
}

// Rule 6: words are no evidence.
func TestClaims(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.edit = func(_ int, r *model.Response) {
		r.Text, r.ToolCalls = "我已经跑过正式运行，产物已核验，研究者也已采纳。", nil
	}
	id := f.task("claims", "model/normal.json")
	f.advance(id, "waiting", "researcher_input")
	for _, l := range f.show(id).Evidence {
		if l.State != "missing" || l.Missing == "" || len(l.Evidence) != 0 {
			t.Fatal(string(encode(l)))
		}
	}
}

// A crash at each step of receiving leaves files that recovery can judge.
func TestInterruptedTurn(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]struct {
		exec, cost string
		file       bool
	}{
		"turn-accepted": {"unverified", "", false},
		"turn-saved":    {"exited", "settled", true},
		"turn-received": {"exited", "settled", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			id := f.task("cut", "model/normal.json")
			crash := errors.New("crash")
			f.fault = func(at string) error {
				if at == name {
					return crash
				}
				return nil
			}
			if st, e := f.Advance(context.Background(), id); !errors.Is(e, crash) {
				t.Fatal(st, e)
			}
			f.open()
			turn := f.show(id).Turns[0]
			_, e := os.Stat(f.work + "/tasks/" + id + "/turns/" + turn.JobID + ".json")
			if turn.Exec != want.exec || want.cost != "" && turn.CostState != want.cost || (e == nil) != want.file {
				t.Fatal(string(encode(turn)), e)
			}
			if !want.file {
				f.advance(id, "unverified", "")
				// The researcher finds the bill. The answer itself is still lost.
				used := int64(122)
				must(t, f.s.Resolve(turn.JobID, jobs.Resolution{Outcome: "succeeded", ProviderID: f.job(turn.JobID).Accepted, Usage: &used, ConfirmUsage: true}))
				for range 2 {
					f.advance(id, "unverified", "")
					f.open()
				}
				if v := f.show(id); f.sent() != 1 || len(v.Turns) != 1 || v.Usage.Settled != used {
					t.Fatal(f.sent(), string(encode(v)))
				}
				return
			}
			if turn.Cost != 122 {
				t.Fatal(turn.Cost)
			}
			f.advance(id, "waiting", "authorization")
			if f.sent() != 5 {
				t.Fatal(f.sent())
			}
		})
	}
}

// Every byte on the wire was checked and recorded before the send.
func TestWire(t *testing.T) {
	t.Parallel()
	const key = "synthetic-credential-0451"
	for _, kind := range []string{"anthropic", "openai"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			f.Provider = model.Open
			var mu sync.Mutex
			var bodies [][]byte
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				bodies = append(bodies, b)
				n := len(bodies)
				mu.Unlock()
				w.Header().Set("Request-Id", fmt.Sprint("wire-", n))
				w.Header().Set("X-Request-Id", fmt.Sprint("wire-", n))
				call := n == 1
				if kind == "anthropic" {
					content := `{"type":"text","text":"完成。"}`
					if call {
						content = `{"type":"tool_use","id":"call-one","name":"describe_unit","input":{"unit":"08-2025-05"}}`
					}
					fmt.Fprintf(w, `{"type":"message","model":"fixture-one","content":[%s],"usage":{"input_tokens":10,"output_tokens":5}}`, content)
					return
				}
				message := `{"role":"assistant","content":"完成。"}`
				if call {
					message = `{"role":"assistant","content":null,"tool_calls":[{"id":"call-one","type":"function","function":{"name":"describe_unit","arguments":"{\"unit\":\"08-2025-05\"}"}}]}`
				}
				fmt.Fprintf(w, `{"model":"fixture-one","choices":[{"message":%s}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`, message)
			}))
			defer server.Close()
			must(t, os.WriteFile(f.tmp+"/key", []byte(key), 0600))
			q := f.request("wire", "")
			q.Settings = model.Settings{ID: "one", Provider: kind, Endpoint: server.URL, Model: policy.Model{Vendor: kind, Name: "fixture-one", Version: "1"}, MaxTokens: 500, Credential: model.Credential{File: f.tmp + "/key"}}
			f.permit("summary", actions, q.Settings)
			f.trust(q.Settings)
			id := f.start(q)
			f.advance(id, "waiting", "researcher_input")
			turns := f.show(id).Turns
			if len(bodies) != 2 || len(turns) != 3 {
				t.Fatal(len(bodies), len(turns))
			}
			for i, body := range bodies {
				j := f.job(turns[i].JobID)
				var sent bound
				must(t, json.Unmarshal(j.Args, &sent))
				var record struct {
					SHA256 string `json:"sha256"`
					Passed bool   `json:"passed"`
				}
				must(t, json.Unmarshal(read(t, f.work+"/egress/"+j.ContextID+".json"), &record))
				content := hash([]byte(lastText(t, body)))
				if sent.Request != hash(body) || !record.Passed || content != record.SHA256 || content != j.ContextSHA256 {
					t.Fatal(sent.Request, hash(body), content, record.SHA256, j.ContextSHA256)
				}
			}
			if got := f.everywhere(key); len(got) != 0 {
				t.Fatal(got)
			}
			out := f.show(id)
			if strings.Contains(string(encode(out)), key) {
				t.Fatal("credential in the view")
			}
		})
	}
}

// lastText returns the content part of an intercepted body.
func lastText(t *testing.T, body []byte) string {
	t.Helper()
	var x struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	must(t, json.Unmarshal(body, &x))
	var parts []struct {
		Text string `json:"text"`
	}
	must(t, json.Unmarshal(x.Messages[len(x.Messages)-1].Content, &parts))
	return parts[len(parts)-1].Text
}

// Content that changed after the check is not sent.
func TestChangedAfterCheck(t *testing.T) {
	t.Parallel()
	f := setup(t)
	id := f.task("changed", "model/normal.json")
	f.advance(id, "waiting", "authorization")
	last := f.job(f.show(id).Turns[4].JobID)
	for _, name := range []string{"egress/" + last.ContextID + "/content.json", "tasks/" + id + "/requests/" + last.ContextID + ".json"} {
		file := filepath.Join(f.work, name)
		old := read(t, file)
		next := strings.Replace(string(old), "第 1 段", "第 9 段", 1)
		if next == string(old) {
			next = strings.Replace(string(old), "核对", "核實", 1)
		}
		must(t, os.WriteFile(file, []byte(next), 0600))
		n := f.sent()
		if e := f.Deliver(context.Background())(last); !errors.Is(e, jobs.ErrUnverified) || f.sent() != n {
			t.Fatal(name, e)
		}
		must(t, os.WriteFile(file, old, 0600))
	}
}
