package tree

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

var (
	p1 = Key{Proposal, "p1"}
	b1 = Key{Branch, "b1"}
	b2 = Key{Branch, "b2"}
	r1 = Key{Run, "r1"}
)

func on(kind, id string, version int) refs.Ref {
	return refs.Ref{Study: study, Kind: kind, ID: id, Version: version}
}

// waiting is a proposal that waits for two things, one of them told twice.
func waiting() given {
	g := given{Decisions: {}}
	run := Identity{RunAuthorization, on(Proposal, "p1", 0), "", "preview-1"}
	grant := Identity{ToolGrant, on(Proposal, "p1", 0), "step", "arguments"}
	g.part(Proposals).Facts = []Fact{{Key: p1, Label: "试一试"}}
	g.part(Proposals).Duties = []Duty{{Identity: run, From: Origin{ID: "proposals/p1"}, Nodes: []Key{p1}}}
	step := run
	step.OriginStep = "step"
	g.part(Jobs).Duties = []Duty{{Identity: step, From: Origin{ID: "jobs/j1"}, Nodes: []Key{p1}}, {Identity: grant, From: Origin{ID: "jobs/j1"}, Nodes: []Key{p1}}}
	g.part(Night).Notices = []Notice{{Origin: Origin{ID: "n1", Read: true}, RefersTo: &grant, Decision: true, Nodes: []Key{p1}}}
	return g
}

func item(t *testing.T, v *View, obligation string) Item {
	t.Helper()
	i := slices.IndexFunc(v.items, func(x Item) bool { return x.Obligation == obligation })
	if i < 0 {
		t.Fatal("no item", obligation)
	}
	return v.items[i]
}

func TestS01_R01_09_Pending(t *testing.T) {
	t.Parallel()
	g := waiting()
	x := open(t, g)
	v := view(t, x)
	if len(v.items) != 2 {
		t.Fatal("one question is not one item:", len(v.items))
	}
	run, grant := item(t, v, RunAuthorization), item(t, v, ToolGrant)
	same(t, "the proposal and its step ask the same", run.AlsoFrom, []Voice{{Origin: Origin{Proposals, "proposals/p1", false}}})
	same(t, "a read notice settles nothing", grant.AlsoFrom, []Voice{{Origin: Origin{Night, "n1", true}}})
	raw, e := json.Marshal(run)
	must(t, e)
	for _, field := range []string{"question", "original", "options", "reason", "delay", "decide_by", "evidence"} {
		if !strings.Contains(string(raw), `"`+field+`":null`) {
			t.Error("made up", field, string(raw))
		}
	}

	// Each duty ends by itself.
	g[Jobs].Duties[0].Settled, g[Proposals].Duties[0].Settled = true, true
	if v = view(t, x); len(v.items) != 1 || v.items[0].Obligation != ToolGrant {
		t.Fatal("one authorization settled the other duty")
	}
	// The notice of a settled duty is no new question.
	g[Jobs].Duties[1].Settled = true
	if v = view(t, x); len(v.items) != 0 {
		t.Fatalf("a settled question came back: %+v", v.items)
	}
}

func TestPendingEnds(t *testing.T) {
	t.Parallel()
	plan := Identity{Deadline, on("plan", "night", 1), "", "x"}
	input := Identity{ResearcherInput, on("night_item", "i1", 0), "", "x"}
	for _, c := range []struct {
		name string
		put  func(given)
		left []string
	}{
		{"rejected", func(g given) { g[Decisions].Verdicts = []Verdict{{Node: p1, State: Rejected}} }, nil},
		{"deferred", func(g given) { g[Decisions].Verdicts = []Verdict{{Node: p1, State: Deferred}} }, nil},
		{"adopted", func(g given) { g[Decisions].Verdicts = []Verdict{{Node: p1, State: Adopted}} }, []string{RunAuthorization, ToolGrant}},
		{"another proposal", func(g given) {
			g[Decisions].Verdicts = []Verdict{{Node: Key{Proposal, "p2"}, State: Rejected}}
		}, []string{RunAuthorization, ToolGrant}},
		{"deadline", func(g given) {
			g[Night].Notices = []Notice{{Origin: Origin{ID: "d"}, RefersTo: &plan, Decision: true}}
		}, []string{Deadline, RunAuthorization, ToolGrant}},
		{"new plan", func(g given) {
			g[Night].Notices = []Notice{{Origin: Origin{ID: "d"}, RefersTo: &plan, Decision: true}}
			g[Night].Latest = []refs.Ref{on("plan", "night", 2)}
		}, []string{RunAuthorization, ToolGrant}},
		{"needs a decision", func(g given) {
			g[Night].Duties = []Duty{{Identity: input}}
		}, []string{ResearcherInput, RunAuthorization, ToolGrant}},
		{"decision made", func(g given) {
			g[Night].Duties = []Duty{{Identity: input}}
			g[Decisions].Cited = []refs.Ref{input.Object, on(Proposal, "p1", 0)}
		}, []string{RunAuthorization, ToolGrant}},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := waiting()
			c.put(g)
			left := []string(nil)
			for _, x := range view(t, open(t, g)).items {
				left = append(left, x.Obligation)
			}
			same(t, "left", left, c.left)
		})
	}
}

func TestKeepAndLater(t *testing.T) {
	t.Parallel()
	g := waiting()
	x := open(t, g)
	now := clock
	x.Now = func() time.Time { return now }
	before := view(t, x).Graph()
	run, grant := item(t, view(t, x), RunAuthorization), item(t, view(t, x), ToolGrant)
	files := hashes(t, x.Root.Name())
	view(t, x).Pending() // looking and closing again
	unchanged(t, x.Root.Name(), files)
	if !run.Remind {
		t.Fatal("closing counts as an answer")
	}

	until := now.Add(time.Hour)
	act(t, x, Action{Kind: KeepAll, Target: run.ID, SourceVersion: run.Version})
	act(t, x, Action{Kind: Later, Target: grant.ID, SourceVersion: grant.Version, Until: &until})
	v := view(t, x)
	run, grant = item(t, v, RunAuthorization), item(t, v, ToolGrant)
	if !run.Kept || run.Remind || grant.Later == nil || grant.Remind {
		t.Fatalf("still reminds: %+v %+v", run, grant)
	}
	// Neither decides anything about the proposal, nor lets it run.
	after := v.Graph()
	if after.SHA256 != before.SHA256 || after.Nodes[0].State != Open || after.Nodes[0].Pending != 2 {
		t.Fatalf("putting off decided something: %+v", after.Nodes[0])
	}
	names := []string{}
	list, e := os.ReadDir(x.Root.Name())
	must(t, e)
	for _, d := range list {
		names = append(names, d.Name())
	}
	same(t, "written", names, []string{stateDir})

	now = until
	if v = view(t, x); !item(t, v, ToolGrant).Remind || item(t, v, RunAuthorization).Remind {
		t.Fatal("later has a time, and keeping has none")
	}
	now = clock
	question := "现在有第三种做法"
	g[Jobs].Duties[0].Question, g[Jobs].Duties[1].Question = &question, &question
	if v = view(t, x); !item(t, v, RunAuthorization).Remind || !item(t, v, ToolGrant).Remind {
		t.Fatal("a new version of the source has to come up again")
	}
}

func TestS01_R01_10_Progress(t *testing.T) {
	t.Parallel()
	at := func(minute int) string {
		return clock.Add(time.Duration(minute) * time.Minute).Format(time.RFC3339Nano)
	}
	g := given{Decisions: {}}
	g.part(Runs).Facts = []Fact{{Key: b1, Testing: "这个假设的原文", Standing: Resulted}}
	jobs := g.part(Jobs)
	jobs.Works = []Work{{ID: "j1", Nodes: []Key{b1}, Seat: "first", State: Running, At: at(1)}, {ID: "j0", Nodes: []Key{b1}, Seat: "second", State: Done, At: at(9)}}
	event := func(name string, minute int) {
		jobs.Moments = append(jobs.Moments, Moment{Nodes: []Key{b1}, Event: name, At: at(minute), Log: "log", Seq: int64(minute)})
	}
	s := example(t)
	for i, name := range s.Signals {
		event(name, i+1)
	}
	x := open(t, g)
	sum, e := view(t, x).Summary(b1)
	must(t, e)
	same(t, "a heartbeat is no progress", sum.Activity.LastProgress, s.want.Heartbeat)
	if sum.Activity.State != Running || *sum.Who != "first" || *sum.Testing != "这个假设的原文" || sum.Next != nil || sum.LastChange != nil {
		t.Fatalf("%+v", sum)
	}
	for minute, name := range []string{Queued, Receipt, "heartbeat", Queued, Started, "retry", "output"} {
		event(name, 10+minute)
	}
	sum, e = view(t, x).Summary(b1)
	must(t, e)
	same(t, "progress", sum.Activity.LastProgress, Change{at(11), Receipt})
	same(t, "change", sum.LastChange, Change{at(14), Started})

	// Each of these is apart from being at work.
	for _, state := range []string{Queued, Waiting, Paused, Done} {
		jobs.Works[0].State = state
		want := state
		if state == Done {
			want = Idle
		}
		if sum, _ = view(t, x).Summary(b1); sum.Activity.State != want {
			t.Error(state, "shows as", sum.Activity.State)
		}
	}
	// Nobody is at work, so it is the last who decided.
	if sum.Who != nil {
		t.Error("finished work still has the seat")
	}
	g[Decisions].Verdicts = []Verdict{{Node: b1, State: Adopted, By: "先决定的人", At: at(1)}, {Node: b1, State: Rejected, By: "后决定的人", At: at(2)}}
	if sum, _ = view(t, x).Summary(b1); *sum.Who != "后决定的人" {
		t.Error(*sum.Who)
	}
	if _, e = view(t, x).Summary(Key{Run, "none"}); !errors.Is(e, ErrNotFound) {
		t.Error(e)
	}
}

func TestNext(t *testing.T) {
	t.Parallel()
	g := waiting()
	x := open(t, g)
	question := "先问的"
	g[Jobs].Duties[0].At, g[Proposals].Duties[0].At = "2025-05-01T02:00:00Z", "2025-05-01T02:00:00Z"
	g[Jobs].Duties[1].At, g[Jobs].Duties[1].Question = "2025-05-01T01:00:00Z", &question
	sum, e := view(t, x).Summary(p1)
	must(t, e)
	if sum.Next == nil || sum.Next.Kind != "pending" || *sum.Next.Text != question {
		t.Fatalf("the earliest question comes first: %+v", sum.Next)
	}
	g.part(Sessions).Todos = []Todo{{p1, "t1", "先做这个"}, {p1, "t2", "再做这个"}}
	if sum, _ = view(t, x).Summary(p1); sum.Next.Kind != "todo" || sum.Next.ID != "t1" {
		t.Fatalf("the own list comes first: %+v", sum.Next)
	}
}

func TestS01_R01_11_Fold(t *testing.T) {
	t.Parallel()
	s := example(t)
	x := open(t, s)
	v := view(t, x)
	g := v.Graph()
	counts := map[string][2]int{}
	elsewhere := 0
	for _, i := range v.items {
		if len(i.Nodes) == 0 {
			elsewhere++
		}
	}
	for _, group := range g.Groups {
		counts[*group.Question] = [2]int{group.Pending, group.Unread}
		if !group.Differs {
			t.Error("the study has several questions")
		}
	}
	first := s.Nodes[0].Question
	if counts[first] != [2]int{2, 0} || g.Elsewhere != elsewhere || elsewhere == 0 {
		t.Fatal(counts, g.Elsewhere, elsewhere)
	}
	// Both ways to a selected node stay, whatever is folded.
	made := s.keys[s.Merge.Produced[0]]
	a, e := v.Ancestors(made)
	must(t, e)
	if len(a.Paths) != 2 || a.Truncated {
		t.Fatalf("%+v", a)
	}
	s.part(Jobs).Moments = []Moment{{Nodes: []Key{made, s.keys[s.Merge.Cell]}, Event: Result, Log: "l", Seq: 1}, {Nodes: []Key{made}, Event: "heartbeat", Log: "l", Seq: 2}}
	for _, group := range view(t, x).Graph().Groups {
		want := 0
		if *group.Question == first {
			want = 1
		}
		if group.Unread != want {
			t.Error(*group.Question, group.Unread)
		}
	}
	// A new branch does not move anything else.
	s.part(Runs).Facts = append(s.part(Runs).Facts, Fact{Key: b1, Question: first})
	s.part(Runs).Edges = append(s.part(Runs).Edges, Edge{b1, made, Declared, "new"})
	old, now := ids(v.order), ids(view(t, x).order)
	i := slices.Index(now, "b1")
	same(t, "order", slices.Delete(now, i, i+1), old)
}

type asked struct {
	refuse map[string]bool
	calls  *int
}

func (a asked) Check(_ refs.Study, use string, of refs.Ref) error {
	*a.calls++
	if use != "original" || a.refuse[of.ID] {
		return errors.New("已撤权")
	}
	return nil
}

func shelf() given {
	g := given{Decisions: {}}
	quote := func(id string) *refs.Ref { r := on("passage", id, 1); return &r }
	g.part(Runs).Facts = []Fact{{Key: b1, Label: "主线", Question: "合成问题"}, {Key: r1, At: "2025-05-01T00:00:00Z"}, {Key: b2, Label: "支线"}, {Key: p1, By: "assistant-a"}}
	g[Runs].Edges = []Edge{{r1, b1, Declared, "x"}, {b2, b1, Declared, "x"}, {p1, r1, DerivedFrom, "x"}, {p1, b2, MergeLeft, "x"}}
	g[Runs].Texts = []Text{{r1, InVariable, "Price ＡＢＣ  index", nil}, {r1, InProduct, "合成产品", nil},
		{r1, InSentence, "公开的原句", quote("open")}, {b2, InSentence, "撤回的原句", quote("gone")}, {p1, InSentence, "没有出处的原句", nil}, {p1, InText, "引用撤回的原句", quote("gone")}}
	g[Decisions].Verdicts = []Verdict{{Node: p1, State: Rejected, Reason: "样本期不符", At: "2025-04-01T00:00:00Z"}}
	return g
}

func TestS01_R01_12_Search(t *testing.T) {
	t.Parallel()
	calls := 0
	x := open(t, shelf())
	x.Access = asked{map[string]bool{"gone": true}, &calls}
	act(t, x, Action{Kind: Archive, Target: r1.String()})
	v := view(t, x)
	day := func(s string) *time.Time { d, e := time.Parse(time.DateOnly, s); must(t, e); return &d }
	for _, c := range []struct {
		name string
		q    Query
		want []string
	}{
		{"question", Query{Text: "合成问题"}, []string{"b1"}},
		{"sentence", Query{Sentence: "公开"}, []string{"r1"}},
		{"variable", Query{Variable: " abc INDEX "}, []string{"r1"}},
		{"product", Query{Product: "产品"}, []string{"r1"}},
		{"from", Query{From: day("2025-04-15")}, []string{"r1"}},
		{"to", Query{To: day("2025-05-01")}, []string{"p1"}},
		{"assistant", Query{Assistant: "Assistant-A"}, []string{"p1"}},
		{"rejection", Query{Rejection: "样本期"}, []string{"p1"}},
		{"all together", Query{Variable: "abc", Product: "产品", Text: "r1"}, []string{"r1"}},
		{"one is missing", Query{Variable: "abc", Assistant: "a"}, []string{}},
		{"below", Query{Text: "1", Scope: []Key{r1}}, []string{"r1", "p1"}},
		{"withdrawn", Query{Sentence: "撤回"}, []string{}},
		{"withdrawn in another field", Query{Text: "撤回"}, []string{}},
		{"without a source", Query{Sentence: "没有出处"}, []string{}},
		{"a sentence by the general field", Query{Text: "公开的原句"}, []string{}},
	} {
		f, e := v.Search(c.q)
		must(t, e)
		got := []string{}
		for _, h := range f.Hits {
			got = append(got, h.Node.ID)
		}
		same(t, c.name, got, c.want)
	}
	// What was rejected or archived can be traced back to the root, by every way.
	f, e := v.Search(Query{Rejection: "样本期"})
	must(t, e)
	h := f.Hits[0]
	if h.State != Rejected || h.Matches[0] != (Match{InRejection, "样本期不符"}) || len(h.Ancestors.Paths) != 2 {
		t.Fatalf("%+v", h)
	}
	for _, way := range h.Ancestors.Paths {
		if way[0] != b1 || way[len(way)-1] != p1 {
			t.Error(way)
		}
	}
	if f, _ = v.Search(Query{Variable: "abc"}); f.Hits[0].State != Archived || f.Hits[0].Matches[0].Snippet != "Price ＡＢＣ  index" {
		t.Fatalf("%+v", f.Hits[0])
	}
	for name, q := range map[string]Query{"nothing": {}, "blank": {Text: "  "}, "backwards": {From: day("2025-05-02"), To: day("2025-05-01")}} {
		if _, e := v.Search(q); !errors.Is(e, ErrInvalid) {
			t.Error(name, e)
		}
	}
	if _, e := v.Search(Query{Text: "x", Scope: []Key{{Run, "none"}}}); !errors.Is(e, ErrNotFound) {
		t.Error(e)
	}
}

// What the researcher may not see leaves no trace in an answer: not in the hits,
// their number, their order or an error. The same holds without any check.
func TestSearchLeavesNoTrace(t *testing.T) {
	t.Parallel()
	calls := 0
	with, without := shelf(), shelf()
	without[Runs].Texts = slices.DeleteFunc(without[Runs].Texts, func(x Text) bool { return strings.Contains(x.Value, "撤回") })
	answer := func(g given, a Access, q Query) string {
		x := open(t, g)
		x.Access = a
		f, e := view(t, x).Search(q)
		raw, _ := json.Marshal(f)
		return fmt.Sprint(string(raw), e)
	}
	guard := asked{map[string]bool{"gone": true}, &calls}
	for _, q := range []Query{{Sentence: "撤回的原句"}, {Sentence: "原句"}, {Text: "撤回"}, {Text: "1"}} {
		if a, b := answer(with, guard, q), answer(without, guard, q); a != b {
			t.Errorf("%+v tells of it:\n%s\n%s", q, a, b)
		}
	}
	var f Found
	raw := strings.TrimSuffix(answer(with, nil, Query{Sentence: "公开"}), "<nil>")
	must(t, json.Unmarshal([]byte(raw), &f))
	if f.Total != 0 || f.Originals != originalsUnwired {
		t.Fatalf("originals without a check: %+v", f)
	}
}

func TestSearchLimits(t *testing.T) {
	t.Parallel()
	g := given{Decisions: {}}
	for i := range mostHits + 5 {
		g.part(Runs).Facts = append(g.part(Runs).Facts, Fact{Key: Key{Run, fmt.Sprintf("x%04d", i)}})
	}
	f, e := view(t, open(t, g)).Search(Query{Text: "X"})
	must(t, e)
	if len(f.Hits) != mostHits || f.Total != mostHits+5 {
		t.Fatal(len(f.Hits), f.Total)
	}
	long := strings.Repeat("前", 100) + "目标" + strings.Repeat("后", 100)
	if s := excerpt(long, []rune("目标")); s != strings.Repeat("前", around)+"目标"+strings.Repeat("后", around) {
		t.Error(s)
	}
}

func TestS01_R01_19_Global(t *testing.T) {
	t.Parallel()
	s := example(t)
	x := open(t, s)
	focus := &session.Store{Workspace: x.Root.Name(), Study: study}
	place := lineage.Context{Study: study.ID, Branch: "n5", Run: "n4", Map: "tree", Object: lineage.Object{Kind: "record", ID: "r1"}, Sample: []string{}}
	pos := &session.Position{Place: session.Place{Branch: "n5", Run: "n4", RunSHA256: strings.Repeat("1", 64), Map: "tree", Object: session.Object{Kind: "record", ID: "r1", Version: "1"}, Context: place},
		Viewport: session.Viewport{Map: "tree", Zoom: 2}, Breakpoint: new("bp"), Version: 1, Filters: map[string]json.RawMessage{}}
	_, _, e := focus.WriteBreakpoint(session.Write{BPID: "bp", RequestID: "enter", Event: &session.Event{Actor: "researcher", Type: "edit", RequestID: "enter", Surface: "note", Pos: pos},
		Breakpoint: session.Breakpoint{Place: pos.Place, Viewport: pos.Viewport, Kind: "edit", Editor: session.Editor{Surface: "note", Target: json.RawMessage(`"r1"`), Fields: map[string]json.RawMessage{"text": json.RawMessage(`"草稿"`)}, Focus: session.Focus{Field: "text", Start: 1, End: 1, Direction: "none"}}}})
	must(t, e)
	left, e := focus.Restore()
	must(t, e)
	kept := hashes(t, filepath.Join(x.Root.Name(), "sessions"))

	// Two looks reach different places in the logs. Neither takes anything back.
	for _, logs := range s.Progress {
		moments := []Moment{}
		for log, seq := range logs {
			moments = append(moments, Moment{Event: Receipt, Log: log, Seq: seq})
		}
		s.part(Jobs).Moments = moments
		g, e := x.Global(study)
		must(t, e)
		act(t, x, Action{Kind: Viewed, Snapshot: *g.SnapshotID})
	}
	st, e := x.load(study)
	must(t, e)
	same(t, "progress", st.seen.Logs, s.want.Progress)

	moments := []Moment{}
	for id, done := range s.Away.Completions {
		moments = append(moments, Moment{Nodes: []Key{s.keys[id]}, Event: Receipt, At: done.At, Log: done.Source, Seq: done.Seq})
	}
	s.part(Jobs).Moments = moments
	unseen := []string{}
	g, e := x.Global(study)
	must(t, e)
	for _, lane := range g.Lanes {
		for _, m := range lane.News {
			unseen = append(unseen, ids(m.Nodes)...)
		}
	}
	same(t, "work that ended while nobody looked is new", unseen, s.want.Unseen)

	// Looking around is no activity, and the way back leads to the same place.
	unchanged(t, filepath.Join(x.Root.Name(), "sessions"), kept)
	back, e := focus.Restore()
	must(t, e)
	same(t, "focus", back, left)
}

func TestGlobalObjects(t *testing.T) {
	t.Parallel()
	g := given{Decisions: {}}
	g.part(Runs).Facts = []Fact{{Key: b1, Label: "一"}, {Key: b2, Label: "二"}, {Key: r1}}
	g[Runs].Edges = []Edge{{r1, b1, Declared, "x"}}
	g[Runs].Moments = []Moment{{Nodes: []Key{r1}, Event: Result, Object: r1}, {Nodes: []Key{b2}, Event: Created, Object: Key{Proposal, "p9"}}}
	// The job of a run that is on record itself is not a second piece of news.
	g.part(Jobs).Moments = []Moment{{Nodes: []Key{r1}, Event: Result, Log: "l", Seq: 4, Object: r1}, {Nodes: []Key{b1}, Event: Started, Log: "l", Seq: 5}}
	g.part(Night).Notices = []Notice{{Origin: Origin{ID: "n1"}, Nodes: []Key{b2}, Important: true}, {Origin: Origin{ID: "n2"}, Nodes: []Key{b2}}}
	x := open(t, g)
	news := func() (string, Global) {
		all, e := x.Global(study)
		must(t, e)
		out := ""
		for _, l := range all.Lanes {
			out += fmt.Sprintf("%s %d %d;", l.Node.ID, len(l.News), len(l.Important))
		}
		return out, all
	}
	now, first := news()
	same(t, "news", now, "b1 1 0;b2 1 1;")
	if _, again := news(); *again.SnapshotID != *first.SnapshotID {
		t.Error("one look has two snapshots")
	}
	// Only the branch that was looked at is seen.
	act(t, x, Action{Kind: Viewed, Snapshot: *first.SnapshotID, Scope: []Key{b2}})
	now, _ = news()
	same(t, "one lane", now, "b1 1 0;b2 0 0;")
	// What came after the snapshot is new, although it was there before "viewed".
	g[Runs].Moments = append(g[Runs].Moments, Moment{Nodes: []Key{b2}, Event: Decision, Object: Key{Decision, "d1"}})
	act(t, x, Action{Kind: Viewed, Snapshot: *first.SnapshotID})
	now, _ = news()
	same(t, "all lanes", now, "b1 0 0;b2 1 0;")
	// The same progress gives the same answer.
	a, b := view(t, x).global(), view(t, x).global()
	same(t, "again", a, b)
}
