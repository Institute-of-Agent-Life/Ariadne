package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func question(n int, r *model.Response) {
	r.ToolCalls = nil
	if n == 1 {
		r.ToolCalls = []jobs.ToolCall{{ID: "ask", Name: "note", Arguments: json.RawMessage(`{"kind":"question","text":"以哪个月份为准？"}`)}}
	}
}

// A question leaves the next turn registered, without content or money.
func TestQuestion(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.edit = question
	id := f.task("question", "model/normal.json")
	st := f.advance(id, "waiting", "researcher_input")
	turns := f.show(id).Turns
	j := f.job(st.Job)
	if f.sent() != 1 || len(turns) != 2 || j.Exec != "registered" || j.ContextID != "" || j.ContextSHA256 != "" || j.Cost != 0 {
		t.Fatal(f.sent(), string(encode(j)))
	}
	if _, e := os.Stat(f.work + "/jobs/" + j.ID + "/commitment.json"); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("a waiting turn holds money", e)
	}
	asked := f.events("researcher_asked")
	if len(asked) != 1 || asked[0].JobID != j.ID || !strings.Contains(string(asked[0].Data), turns[0].JobID) {
		t.Fatal(string(encode(asked)))
	}
	// Restarts and repeats change nothing.
	f.open()
	if again := f.advance(id, "waiting", "researcher_input"); again.Job != st.Job || f.sent() != 1 || len(f.events("researcher_asked")) != 1 {
		t.Fatal(again, f.sent())
	}
	in, e := f.AddInput(id, "answer", "以五月为准。")
	must(t, e)
	f.advance(id, "waiting", "researcher_input")
	j = f.job(st.Job)
	turns = f.show(id).Turns
	if f.sent() != 2 || j.Outcome != "succeeded" || j.ContextSHA256 == "" || !slices.Equal(turns[1].Inputs, []string{in.ID}) || !strings.Contains(string(f.bodies[1]), "以五月为准") {
		t.Fatal(f.sent(), string(encode(turns)))
	}
}

func TestQuestionEnds(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*fixture, string){
		"stop": func(f *fixture, id string) { must(f.t, f.Stop(id)) },
		"revoke": func(f *fixture, id string) {
			p, e := policy.Current(f.s, refs.Study{ID: "t01", Synthetic: true})
			must(f.t, e)
			p.Grants = nil
			must(f.t, policy.Publish(f.s, p, true, p.Version))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			f.edit = question
			id := f.task("question", "model/normal.json")
			st := f.advance(id, "waiting", "researcher_input")
			_, e := f.AddInput(id, "answer", "以五月为准。")
			must(t, e)
			end(f, id)
			f.open()
			got, e := f.Advance(context.Background(), id)
			must(t, e)
			if j := f.job(st.Job); got.State != map[string]string{"stop": "stopped", "revoke": "blocked"}[name] || !j.NeverRan() || f.sent() != 1 {
				t.Fatal(got, f.sent(), string(encode(j)))
			}
		})
	}
}

// Rule 9: extra instructions enter the next turn, once for each request id.
func TestInput(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.request("input", "model/normal.json")
	q.Limits.Turns = 4
	f.permit("summary", actions, q.Settings)
	f.trust(q.Settings)
	id := f.start(q)
	var added Input
	f.edit = func(n int, r *model.Response) {
		if n != 2 {
			return
		}
		// The second turn is under way. It was sent without this text.
		for range 2 {
			in, e := f.AddInput(id, "extra", "只看五月。")
			must(t, e)
			if added.ID != "" && in != added {
				t.Error(in, added)
			}
			added = in
		}
		if _, e := f.AddInput(id, "extra", "只看六月。"); !errors.Is(e, jobs.ErrConflict) {
			t.Error(e)
		}
	}
	f.advance(id, "limit", "")
	turns := f.show(id).Turns
	for i, x := range turns {
		if got := slices.Contains(x.Inputs, added.ID); got != (i == 2) {
			t.Error(i, x.Inputs)
		}
	}
	for i, body := range f.bodies {
		if got := strings.Count(string(body), "只看五月"); got != map[bool]int{true: 1}[i >= 2] {
			t.Error(i, got)
		}
	}
	if n := len(f.show(id).Inputs); n != 2 {
		t.Error(n)
	}
}

// The same request id is one task and one run, across restarts and processes.
func TestRestarts(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.request("again", "model/normal.json")
	id := f.task(q.RequestID, "model/normal.json")
	q.Copy = f.copied(id)
	same := func() {
		t.Helper()
		f.open()
		again, e := f.Create(q)
		must(t, e)
		if again != id {
			t.Fatal(again)
		}
	}
	st := f.advance(id, "waiting", "authorization")
	same()
	if again := f.advance(id, "waiting", "authorization"); again.Job != st.Job || f.sent() != 5 {
		t.Fatal(again, f.sent())
	}
	f.authorize("$group")
	same()
	// Two processes continue at once.
	other, e := Open(f.runs, f.work)
	must(t, e)
	defer other.Close()
	other.Provider = f.provider
	done := make(chan error, 1)
	go func() {
		_, e := other.Advance(context.Background(), id)
		done <- e
	}()
	_, e = f.Advance(context.Background(), id)
	must(t, e)
	must(t, <-done)
	f.advance(id, "completed", "")
	same()
	f.advance(id, "completed", "")
	runs, tools := 0, 0
	origins := map[string]int{}
	for _, x := range f.events("registered") {
		switch j := f.job(x.JobID); j.Kind {
		case "run":
			runs++
			origins[j.OriginStep]++
			if j.Continues != st.Job || j.OriginStep != f.job(st.Job).OriginStep {
				t.Error(string(encode(j)))
			}
		case "tool_call":
			tools++
		}
	}
	if f.sent() != 8 || runs != 1 || tools != 7 {
		t.Fatal(f.sent(), runs, tools)
	}
	if n := len(f.show(id).Turns); n != 8 {
		t.Fatal(n)
	}
}

func TestStopAndLimits(t *testing.T) {
	t.Parallel()
	f := setup(t)
	id := f.task("stop", "model/normal.json")
	f.edit = func(n int, _ *model.Response) {
		if n == 2 {
			must(t, f.Stop(id))
		}
	}
	f.advance(id, "stopped", "")
	v := f.show(id)
	if last := v.Turns[1]; f.sent() != 2 || !v.Stopped || last.CostState != "settled" || last.Reply == "" {
		t.Fatal(string(encode(v.Turns)))
	}
	// Each turn reserves 1000 and costs little more than 100.
	f.edit = nil
	for limit, sent := range map[int64]int{999: 0, 1100: 1, 1130: 2} {
		q := f.request("cost", "model/normal.json")
		q.RequestID, q.Limits.Cost = "cost-"+Letters(string(rune(sent)))[:8], limit
		f.bodies = nil
		id = f.start(q)
		if st := f.advance(id, "limit", ""); f.sent() != sent || len(f.show(id).Turns) != sent {
			t.Error(limit, st, f.sent())
		}
	}
}

func (f *fixture) price(channel string, n int64) {
	f.t.Helper()
	b, e := budget.Current(f.s)
	must(f.t, e)
	if delete(b.Prices, channel+"/model_call"); n >= 0 {
		b.Prices[channel+"/model_call"] = n
	}
	must(f.t, budget.Publish(f.s, b, true, b.Version))
}

// The price that counts is the one at the moment of sending.
func TestPriceAtLaunch(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		limit  int64
		before int64
		change func(*fixture)
		state  string
		sent   int
	}{
		"kept":            {0, 1000, func(f *fixture) {}, "waiting", 5},
		"dearer":          {0, 1000, func(f *fixture) { f.price("one", 5000) }, "blocked", 0},
		"unknown":         {0, 1000, func(f *fixture) { f.price("one", -1) }, "blocked", 0},
		"confirmed":       {900, -1, nil, "limit", 0},
		"confirmed small": {900, -1, nil, "limit", 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			q := f.request("price", "model/normal.json")
			q.Limits.Cost = tc.limit
			f.permit("summary", actions, q.Settings)
			f.trust(q.Settings)
			f.price("one", tc.before)
			id := f.start(q)
			if tc.before < 0 {
				st := f.advance(id, "waiting", "budget_confirm")
				must(t, budget.Confirm(f.s, st.Job, map[int]int64{0: 901, 1: 900}[tc.sent], true))
				if tc.sent == 1 {
					// The next turn needs a price of its own.
					f.advance(id, "waiting", "budget_confirm")
				} else {
					f.advance(id, tc.state, "")
				}
				if f.sent() != tc.sent {
					t.Fatal(f.sent())
				}
				return
			}
			once := false
			f.fault = func(at string) error {
				if at == "turn-launch" && !once {
					once = true
					tc.change(f)
				}
				return nil
			}
			st, e := f.Advance(t.Context(), id)
			must(t, e)
			if v := f.show(id); st.State != tc.state || f.sent() != tc.sent || tc.sent == 0 && (v.Turns[0].Exec != "abandoned" || v.Usage.Held != 0) {
				t.Fatal(st, f.sent(), string(encode(v)))
			}
		})
	}
}

// Creating a task needs the digest of the visible copy.
func TestCreate(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.request("create", "model/normal.json")
	f.permit("summary", actions, q.Settings)
	f.trust(q.Settings)
	if _, e := f.Create(q); !errors.Is(e, ErrInvalid) || !strings.Contains(e.Error(), "summary") {
		t.Fatal(e)
	}
	id := f.start(q)
	changed := q
	changed.Goal = "另一个目标。"
	if _, e := f.Create(changed); !errors.Is(e, jobs.ErrConflict) {
		t.Fatal(e)
	}
	for name, edit := range map[string]func(*Request){
		"study": func(q *Request) { q.Study = "t02" },
		"base":  func(q *Request) { q.Base = "../x" },
		"goal":  func(q *Request) { q.Goal = " " },
		"turns": func(q *Request) { q.Limits.Turns = 0 },
	} {
		bad := q
		bad.RequestID = name
		edit(&bad)
		if _, e := f.Create(bad); e == nil {
			t.Error(name)
		}
	}
	list, e := f.Tasks()
	if e != nil || !slices.Equal(list, []string{id}) {
		t.Fatal(list, e)
	}
}
