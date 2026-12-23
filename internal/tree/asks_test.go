package tree

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Only what waits for a decision ends when one refers to it. A decision can take
// anything as evidence.
func TestCitedAndStillWaiting(t *testing.T) {
	t.Parallel()
	g := given{Decisions: {}}
	input := Identity{ResearcherInput, on("job", "j1", 0), "step", "x"}
	g.part(Jobs).Duties = []Duty{{Identity: input, From: Origin{ID: "jobs/j1"}}}
	g[Decisions].Cited = []refs.Ref{input.Object}
	x := open(t, g)
	if v := view(t, x); len(v.items) != 1 {
		t.Errorf("a decision about something else answered it: %+v", v.items)
	}
	g.part(Night).Notices = []Notice{{Origin: Origin{ID: "n"}, RefersTo: &input, Decision: true}}
	if v := view(t, x); len(v.items) != 1 || v.items[0].OriginUnknown || len(v.items[0].AlsoFrom) != 1 {
		t.Errorf("%+v", v.items)
	}
}

// Three sources speak of one question, and each of them knows something else.
func TestJoinedQuestion(t *testing.T) {
	t.Parallel()
	g := waiting()
	bare, words := g[Proposals].Duties[0].Identity, func(s string) *string { return &s }
	g[Proposals].Duties[0].Asked = Asked{Original: words("提案的原话"), Reason: words("提案的理由"), Evidence: []refs.Ref{on("preview", "p1", 1)}}
	g[Jobs].Duties[0].Asked = Asked{Reason: words("这一步的理由"), Evidence: []refs.Ref{on("job", "j1", 0)}}
	g[Night].Notices = append(g[Night].Notices, Notice{Origin: Origin{ID: "n2"}, RefersTo: &bare, Decision: true, Nodes: []Key{p1},
		Asked: Asked{Question: words("现在运行吗"), Delay: words("晚一天"), Options: []Option{{Label: "运行"}}, Evidence: []refs.Ref{on("plan", "night", 1)}}})
	x := open(t, g)
	run := func() Item {
		t.Helper()
		v := view(t, x)
		if len(v.items) != 2 {
			t.Fatalf("%+v", v.items)
		}
		return item(t, v, RunAuthorization)
	}
	one := run()
	raw, e := json.Marshal(one)
	must(t, e)
	for _, said := range []string{"提案的原话", "提案的理由", "这一步的理由", "现在运行吗", "晚一天", `"运行"`, `"preview"`, `"plan"`, "jobs/j1", "proposals/p1", "n2"} {
		if !strings.Contains(string(raw), said) {
			t.Errorf("lost %s: %s", said, raw)
		}
	}
	if one.OriginStep != "step" || len(one.Evidence) != 3 || len(one.AlsoFrom) != 2 || one.Question == nil || one.Original == nil || *one.Reason != "这一步的理由" {
		t.Errorf("%s", raw)
	}
	// The order in which the sources come makes no difference.
	slices.Reverse(g[Jobs].Duties)
	slices.Reverse(g[Night].Notices)
	same(t, "in another order", run(), one)

	act(t, x, Action{Kind: KeepAll, Target: one.ID, SourceVersion: one.Version})
	if run().Remind {
		t.Fatal("kept, and still reminds")
	}
	// Telling the same once more is nothing new.
	again := Notice{Origin: Origin{ID: "n3"}, RefersTo: &bare, Decision: true, Nodes: []Key{p1}, Asked: Asked{Question: words("现在运行吗")}}
	g[Night].Notices = append(g[Night].Notices, again)
	if run().Remind {
		t.Error("the same words count as a new version")
	}
	for name, change := range map[string]func(){
		"the notice":   func() { g[Night].Notices[2].Asked.Question = words("改了问法") },
		"the proposal": func() { g[Proposals].Duties[0].Reason = words("改了理由") },
		"the evidence": func() { g[Proposals].Duties[0].Evidence = []refs.Ref{on("preview", "p1", 2)} },
	} {
		old := run()
		act(t, x, Action{Kind: KeepAll, Target: old.ID, SourceVersion: old.Version})
		if change(); !run().Remind {
			t.Errorf("%s changed, and nobody is told", name)
		}
	}
}
