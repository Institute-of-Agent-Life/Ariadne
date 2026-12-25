package tree

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestStates(t *testing.T) {
	t.Parallel()
	g := given{Decisions: {}}
	g.part(Runs).Facts = []Fact{{Key: b1}, {Key: r1}, {Key: Key{Start, "start"}}}
	x := open(t, g)
	state := func(k Key) string { return view(t, x).nodes[k].state }
	put := func(v ...Verdict) { g[Decisions].Verdicts = v }

	early, late := "2025-05-01T00:00:00Z", "2025-05-01T00:00:01Z"
	put(Verdict{Node: b1, State: Rejected, Reason: "理由", At: early})
	n := view(t, x).Graph().Nodes[1]
	if n.State != Rejected || n.Verdict.Reason != "理由" || state(r1) != Open {
		t.Fatalf("%+v", n)
	}
	put(Verdict{Node: b1, State: Adopted, At: late}, Verdict{Node: b1, State: Rejected, At: early})
	if state(b1) != Adopted {
		t.Error("the later decision counts")
	}
	put(Verdict{Node: b1, State: Deferred, Reason: "再等等"})
	if n = view(t, x).Graph().Nodes[1]; n.State != Open || n.Verdict.Reason != "再等等" {
		t.Errorf("a deferral ends nothing: %+v", n)
	}
	// An archived node keeps what was decided about it.
	put(Verdict{Node: b1, State: Rejected})
	act(t, x, Action{Kind: Archive, Target: b1.String()})
	if n = view(t, x).Graph().Nodes[1]; n.State != Archived || n.Verdict == nil {
		t.Errorf("%+v", n)
	}
	act(t, x, Action{Kind: Unarchive, Target: b1.String()})
	if state(b1) != Rejected {
		t.Error("the decision is gone")
	}

	// One decision that cannot be read may be about any node, and may have ended
	// what was decided before.
	g[Decisions].Problems = []Problem{{Source: Decisions, Record: "decisions/d1", Reason: "损坏"}}
	v := view(t, x).Graph()
	if v.Nodes[0].State != Unknown || v.Nodes[1].State != Unknown || v.Nodes[1].Verdict == nil || v.Nodes[1].Unverified == "" || v.Nodes[2].State != Unknown {
		t.Errorf("%+v", v.Nodes)
	}
	g[Decisions].Problems[0].Node = &b1
	if state(r1) != Open || state(b1) != Unknown {
		t.Error("a problem of one node is about that one only")
	}
	delete(g, Decisions)
	if state(r1) != Unknown {
		t.Error("open, although nobody asked for decisions")
	}
}

func TestSourcesTold(t *testing.T) {
	t.Parallel()
	g := given{Runs: {}, Jobs: {Unreadable: "日志打不开"}}
	v := view(t, open(t, g))
	got := map[string]string{}
	for _, s := range v.Pending().Sources {
		got[s.Name] = s.State + s.Reason
	}
	if got[Runs] != Connected || got[Jobs] != Unreadable+"日志打不开" {
		t.Error(got)
	}
	for _, name := range []string{Night, Deliberation, Rulesets, Sessions, Coding, Library, Proposals, Decisions} {
		if got[name] != Unwired+"未接入" {
			t.Error(name, got[name])
		}
	}
	if _, e := open(t, g).Open(refs.Study{ID: "../x"}); !errors.Is(e, ErrInvalid) {
		t.Error(e)
	}
}

func TestParents(t *testing.T) {
	t.Parallel()
	g := given{Decisions: {}}
	g.part(Runs).Facts = []Fact{{Key: b1}, {Key: b2}, {Key: r1}}
	x := open(t, g)
	conflicts := func(edges ...Edge) []Clash {
		g[Runs].Edges = edges
		return view(t, x).Graph().Conflicts
	}
	if c := conflicts(Edge{b2, b1, Declared, "a"}, Edge{b2, b1, Declared, "b"}, Edge{b2, r1, CommonBase, "c"}, Edge{b2, r1, DerivedFrom, "d"}); len(c) != 0 {
		t.Errorf("%+v", c)
	}
	c := conflicts(Edge{b2, b1, Declared, "a"}, Edge{b2, r1, Declared, "b"})
	if len(c) != 1 || c[0].Node != b2 || c[0].Parents[0].Source != "a" || c[0].Parents[1].Source != "b" {
		t.Errorf("%+v", c)
	}
	if n := view(t, x).nodes[b2]; len(n.parents) != 2 {
		t.Error("one of two sources was believed", n.parents)
	}
	// One source calls it a root, the other does not.
	if c = conflicts(Edge{Child: b2, Kind: Declared, Source: "a"}, Edge{b2, b1, Declared, "b"}); len(c) != 1 || len(c[0].Parents) != 2 {
		t.Errorf("%+v", c)
	}
	if edges := view(t, x).Graph().Edges; len(edges) != 1 {
		t.Errorf("%+v", edges)
	}
	// A parent that nobody has a record of is there, and says so.
	conflicts(Edge{b2, Key{Branch, "lost"}, Declared, "a"})
	if n := view(t, x).nodes[Key{Branch, "lost"}]; n == nil || n.Problem == "" {
		t.Errorf("%+v", n)
	}
	// A node can be its own parent.
	conflicts(Edge{b2, b2, Declared, "a"})
	v := view(t, x)
	a, e := v.Ancestors(b2)
	must(t, e)
	if !v.nodes[b2].cycle || v.nodes[b1].cycle || len(a.Paths) != 1 || len(a.Paths[0]) != 2 {
		t.Errorf("%+v", a)
	}
	if _, e = v.Ancestors(Key{Run, "none"}); !errors.Is(e, ErrNotFound) {
		t.Error(e)
	}
}

func TestQuestions(t *testing.T) {
	t.Parallel()
	start := Key{Start, "start"}
	g := given{Decisions: {}}
	g.part(Runs).Facts = []Fact{{Key: b1, Question: "一"}, {Key: b2, Question: "二"}, {Key: r1}, {Key: Key{Run, "alone"}}}
	g[Runs].Edges = []Edge{{r1, b2, Declared, "x"}}
	x := open(t, g)
	v := view(t, x).Graph()
	if len(v.Groups) != 3 || !v.Groups[0].Differs || *v.Groups[1].Question != "二" || len(v.Groups[1].Members) != 2 || v.Groups[2].Question != nil {
		t.Fatalf("%+v", v.Groups)
	}
	g.part(Library).Facts = []Fact{{Key: start, Question: "起点的问题"}}
	v = view(t, x).Graph()
	if len(v.Groups) != 1 || *v.Groups[0].Question != "起点的问题" || !v.Groups[0].Differs || len(v.Groups[0].Members) != 5 {
		t.Fatalf("%+v", v.Groups)
	}
}

// Two ways at each of forty steps make more paths than anybody could list.
func TestPathsEnd(t *testing.T) {
	t.Parallel()
	g := given{Decisions: {}}
	at := func(side string, i int) Key { return Key{Run, fmt.Sprintf("%s%03d", side, i)} }
	for i := range 40 {
		for _, side := range []string{"a", "b"} {
			g.part(Runs).Edges = append(g.part(Runs).Edges, Edge{at(side, i+1), at("a", i), MergeLeft, "x"}, Edge{at(side, i+1), at("b", i), MergeRight, "x"})
		}
	}
	v := view(t, open(t, g))
	begun := time.Now()
	a, e := v.Ancestors(at("a", 40))
	must(t, e)
	if len(a.Paths) != mostPaths || !a.Truncated || time.Since(begun) > 10*time.Second {
		t.Fatal(len(a.Paths), a.Truncated, time.Since(begun))
	}
	if a, _ = v.Ancestors(at("a", 6)); len(a.Paths) != 64 || a.Truncated {
		t.Fatal("exactly as many as fit are all of them", len(a.Paths), a.Truncated)
	}
}

func TestSameAnswer(t *testing.T) {
	t.Parallel()
	s := example(t)
	x := open(t, s)
	want := view(t, x)
	for _, p := range s.given {
		slices.Reverse(p.Facts)
		slices.Reverse(p.Edges)
		slices.Reverse(p.Duties)
		slices.Reverse(p.Notices)
	}
	got := view(t, x)
	same(t, "graph", got.Graph(), want.Graph())
	same(t, "pending", got.Pending(), want.Pending())
	same(t, "global", got.global(), want.global())
	s.part(Jobs).Works = []Work{{ID: "j", Nodes: []Key{s.keys["n0"]}, State: Running}}
	if view(t, x).Graph().SHA256 != want.Graph().SHA256 {
		t.Error("work changed the tree")
	}
	s.part(Runs).Facts = append(s.part(Runs).Facts, Fact{Key: b1})
	if view(t, x).Graph().SHA256 == want.Graph().SHA256 {
		t.Error("a new node did not")
	}
}

// Thousands of nodes in one long chain and in one wide fan.
func BenchmarkOpen(b *testing.B) {
	for _, size := range []int{1000, 5000, 20000} {
		g := given{Decisions: {}}
		for i := range size {
			k, up := Key{Proposal, fmt.Sprintf("p%05d", i)}, Key{Proposal, fmt.Sprintf("p%05d", (i-1)/2)}
			if i > size/2 {
				up = Key{Proposal, fmt.Sprintf("p%05d", i-1)}
			}
			g.part(Proposals).Facts = append(g.part(Proposals).Facts, Fact{Key: k, Label: "提案", Question: "问题"})
			if i > 0 {
				g[Proposals].Edges = append(g[Proposals].Edges, Edge{k, up, DerivedFrom, "x"})
			}
			g[Proposals].Moments = append(g[Proposals].Moments, Moment{Nodes: []Key{k}, Event: Created, Object: k})
			g[Proposals].Duties = append(g[Proposals].Duties, Duty{Identity: Identity{RunAuthorization, on(Proposal, k.ID, 0), "", "x"}, Nodes: []Key{k}})
		}
		x := &Tree{Sources: []Source{g}, Now: func() time.Time { return clock }}
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			for b.Loop() {
				v := x.view(study, state{})
				v.Graph()
				v.global()
				if _, e := v.Search(Query{Text: "提案"}); e != nil {
					b.Fatal(e)
				}
			}
		})
	}
}

// Times may be written with another offset or with parts of a second. As texts the
// earlier one of each pair here would be the later.
func TestTimesAreInstants(t *testing.T) {
	t.Parallel()
	for _, at := range [][2]string{{"2025-05-01T09:00:00+08:00", "2025-05-01T02:00:00Z"}, {"2025-05-01T02:00:00Z", "2025-05-01T02:00:00.5Z"}} {
		early, late := at[0], at[1]
		for _, order := range [][]string{{early, late}, {late, early}} {
			g := given{Runs: {Facts: []Fact{{Key: r1}}}, Decisions: {}}
			for _, at := range order {
				by, state := "first", Rejected
				if at == late {
					by, state = "second", Adopted
				}
				g[Runs].Moments = append(g[Runs].Moments, Moment{Nodes: []Key{r1}, Event: Result, At: at, Object: Key{Run, by}})
				g[Decisions].Verdicts = append(g[Decisions].Verdicts, Verdict{Node: r1, State: state, By: by, At: at, Decision: by})
			}
			v := view(t, open(t, g))
			s, e := v.Summary(r1)
			must(t, e)
			if v.nodes[r1].state != Adopted || s.LastChange.At != late || *s.Who != "second" {
				t.Errorf("%s: %s, %+v, %s", order, v.nodes[r1].state, s.LastChange, *s.Who)
			}
			if news := v.news(); len(news) != 2 || news[0].At != early {
				t.Errorf("%s: %+v", order, news)
			}
		}
	}
}
