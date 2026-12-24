package tree

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	papers "github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// everything has the name of every folder and lock file as well.
func everything(t *testing.T, dir string) []string {
	t.Helper()
	files := hashes(t, dir)
	out := []string{}
	must(t, filepath.WalkDir(dir, func(p string, _ os.DirEntry, e error) error {
		out = append(out, p+" "+files[p])
		return e
	}))
	return out
}

// A change that a crash cut short is not for the tree to finish or to take back.
func TestInterruptedWriter(t *testing.T) {
	t.Parallel()
	for _, at := range []string{"marked", "committed", "published"} {
		t.Run(at, func(t *testing.T) {
			t.Parallel()
			d := setup(t)
			me := refs.Researcher()
			_, e := d.from.Library.SaveStart(t01, me, papers.StartRequest{RequestID: "a", Kind: "question", Original: "第一版"})
			must(t, e)
			func() {
				defer func() { recover() }()
				w := &papers.Store{Journal: &refs.Journal{Root: d.Workspace(), Fault: func(now string) {
					if now == at {
						panic(at)
					}
				}}}
				_, e = w.SaveStart(t01, me, papers.StartRequest{RequestID: "b", BaseVersion: 1, Kind: "question", Original: "第一版", Question: &papers.Question{}})
				t.Error("was not cut short", e)
			}()
			before := everything(t, d.work)
			v := d.see(t, t01)
			v.Graph()
			v.Pending()
			_, e = v.Search(Query{Text: "第一版"})
			must(t, e)
			if now := everything(t, d.work); !slices.Equal(now, before) {
				t.Errorf("the tree changed files\n%v\n%v", now, before)
			}
			s := v.Sources[slices.IndexFunc(v.Sources, func(s SourceState) bool { return s.Name == Library })]
			if at == "published" {
				if n := v.nodes[Key{Start, refs.Sole}]; s.State != Connected || n == nil || n.Evidence[0].Version != 2 {
					t.Errorf("%+v %+v", s, n)
				}
			} else if s.State != Unreadable || !strings.Contains(s.Reason, "重新打开") || v.nodes[Key{Run, d.base}] == nil {
				t.Errorf("%+v", s)
			}
			if at != "committed" {
				return
			}
			// Without its mark no writer will finish it, so the tree does not say so.
			marks, e := filepath.Glob(d.work + "/intents/" + t01.Dir() + "/open/*")
			must(t, e)
			if len(marks) != 1 {
				t.Fatal(marks)
			}
			must(t, os.Remove(marks[0]))
			v = d.see(t, t01)
			s = v.Sources[slices.IndexFunc(v.Sources, func(s SourceState) bool { return s.Name == Library })]
			if s.State != Unreadable || strings.Contains(s.Reason, "重新打开") || v.nodes[Key{Start, refs.Sole}] != nil {
				t.Errorf("without a mark: %+v", s)
			}
		})
	}
}

// Each record of the library stands for itself.
func TestDamagedLibrary(t *testing.T) {
	t.Parallel()
	d := setup(t)
	l, me := d.from.Library, refs.Researcher()
	start, e := l.SaveStart(t01, me, papers.StartRequest{RequestID: "s", Kind: "phenomenon", Original: "起点的问题", Phenomenon: &papers.Observed{Scene: "页面", Falsifiers: []string{"相反的观察"}}})
	must(t, e)
	last := map[string]refs.Object{}
	for i, id := range []string{"d1", "d1", "d2"} {
		plan := papers.Plan{Phenomenon: start.Ref, StopWhen: "够了", Searched: []papers.RefOrText{{Text: "合成检索"}}, NextTest: papers.NextTest{What: "再看一次"}, Explanations: []papers.Explanation{{ID: "a", Text: "解释" + id}}}
		o, e := l.SaveDirection(t01, me, papers.DirectionRequest{Head: papers.Head{RequestID: d.id("d"), ID: id, BaseVersion: i % 2}, Plan: plan})
		must(t, e)
		last[id] = o
	}
	for _, id := range []string{"i1", "i2"} {
		_, e = l.SaveIdea(t01, me, papers.IdeaRequest{Head: papers.Head{RequestID: id, ID: id}, Idea: papers.Idea{Text: "念头" + id, Anchor: last["d2"].Ref, Kind: "note"}})
		must(t, e)
	}
	root, d1, d2 := Key{Start, refs.Sole}, Key{Direction, "d1"}, Key{Direction, "d2"}
	finds := func(v *View, text string) bool {
		f, e := v.Search(Query{Text: text})
		must(t, e)
		return len(f.Hits) == 1
	}
	if v := d.see(t, t01); len(v.Problems) != 0 || !finds(v, "念头i1") || !finds(v, "念头i2") {
		t.Fatalf("%+v", v.Problems)
	}
	in := func(dir string) string { return d.work + "/" + dir + "/" + t01.Dir() }

	back := d.away(t, in("directions")+"/d1/v1.json")
	v := d.see(t, t01)
	if v.nodes[d1] == nil || v.nodes[d1].Problem == "" || v.nodes[d2] == nil || v.nodes[d2].Problem != "" || v.nodes[root].Problem != "" || !v.tells("direction/d1") || !finds(v, "念头i1") {
		t.Errorf("one direction has a gap: %+v", v.Problems)
	}
	back()
	back = d.away(t, in("ideas")+"/i1/v1.json")
	if v = d.see(t, t01); !v.tells("idea/i1") || !finds(v, "念头i2") || v.nodes[d2].Problem != "" {
		t.Errorf("one idea is empty: %+v", v.Problems)
	}
	back()
	back = d.away(t, in("starts"))
	v = d.see(t, t01)
	if n := v.nodes[root]; n == nil || n.Problem == "" || !v.tells("starts") || v.nodes[d1] == nil || v.nodes[d1].Label != "解释d1" || v.nodes[d2] == nil || !finds(v, "念头i1") {
		t.Errorf("the start is gone: %+v", v.Problems)
	}
	back()
	back = d.away(t, in("directions")+"/d2")
	if v = d.see(t, t01); !v.tells("direction/d2") || v.nodes[d1].Problem != "" {
		t.Errorf("an idea names a direction that is gone: %+v", v.Problems)
	}
	list := d.away(t, in("intents")) // nothing else says that it was there
	if v = d.see(t, t01); !v.tells("direction/d2") || v.nodes[d2] == nil || v.nodes[d2].Problem == "" {
		t.Errorf("only an idea names a direction that is gone: %+v", v.Problems)
	}
	list()
	back()
	// The version before the last one does not take its place, and what is lost
	// altogether is not said never to have been.
	for _, name := range []string{"/d1/v2.json", "/d1", ""} {
		back = d.away(t, in("directions")+name)
		v = d.see(t, t01)
		if n := v.nodes[d1]; n == nil || n.Problem == "" || n.Label != "d1" || !v.tells("direction/d1") || (v.nodes[d2].Problem != "") != (name == "") {
			t.Errorf("directions%s is gone: %+v", name, v.Problems)
		}
		back()
	}
	for _, name := range []string{"/i1", ""} {
		back = d.away(t, in("ideas")+name)
		if v = d.see(t, t01); !v.tells("idea/i1") || v.tells("idea/i2") != (name == "") {
			t.Errorf("ideas%s is gone: %+v", name, v.Problems)
		}
		back()
	}
	// A version that was changed since it was stored is not what was stored.
	for _, name := range []string{"/d1/v2.json", "/d1/v1.json"} {
		raw, e := os.ReadFile(in("directions") + name)
		must(t, e)
		changed := strings.Replace(string(raw), "再看一次", "改过的下一步", 1)
		if changed == string(raw) {
			t.Fatal("nothing to change")
		}
		must(t, os.WriteFile(in("directions")+name, []byte(changed), 0600))
		v = d.see(t, t01)
		if bad := name == "/d1/v2.json"; v.tells("direction/d1") != bad || (v.nodes[d1].Problem != "") != bad || v.nodes[d2].Problem != "" || finds(v, "改过的下一步") {
			t.Errorf("%s was changed: %+v", name, v.Problems)
		}
		must(t, os.WriteFile(in("directions")+name, raw, 0600))
	}
	// Without the intents, or some of them, nobody knows whether this is all.
	names, e := filepath.Glob(in("intents") + "/i-*.json")
	must(t, e)
	// That one of them is damaged takes nothing from what the others say.
	for _, name := range names {
		raw, e := os.ReadFile(name)
		must(t, e)
		if !strings.Contains(string(raw), `"request_id":"i1"`) {
			continue
		}
		mend := d.spoil(t, name)
		if v = d.see(t, t01); !v.tells("intents") || v.nodes[d1].Problem != "" || v.nodes[d2].Problem != "" || !finds(v, "念头i1") {
			t.Errorf("the intent of an idea is damaged: %+v", v.Problems)
		}
		back = d.away(t, in("directions")+"/d1/v2.json")
		if v = d.see(t, t01); v.nodes[d1].Problem == "" || !v.tells("direction/d1") || v.nodes[d2].Problem != "" || !v.tells("intents") {
			t.Errorf("and a version is gone: %+v", v.Problems)
		}
		back()
		whole, e := os.ReadFile(in("directions") + "/d1/v2.json")
		must(t, e)
		must(t, os.WriteFile(in("directions")+"/d1/v2.json", []byte(strings.Replace(string(whole), "再看一次", "改过的下一步", 1)), 0600))
		if v = d.see(t, t01); v.nodes[d1].Problem == "" || v.nodes[d2].Problem != "" || finds(v, "改过的下一步") {
			t.Errorf("and a version was changed: %+v", v.Problems)
		}
		must(t, os.WriteFile(in("directions")+"/d1/v2.json", whole, 0600))
		mend()
	}
	for _, name := range append(names, in("intents")) {
		back = d.away(t, name)
		if v = d.see(t, t01); v.nodes[d2] == nil || v.nodes[d2].Problem != "" || !v.tells("intents") && name == in("intents") {
			t.Errorf("%s is gone: %+v", filepath.Base(name), v.Problems)
		}
		back()
	}
	last["d3"], e = l.SaveDirection(t01, me, papers.DirectionRequest{Head: papers.Head{RequestID: "d3", ID: "d3"}, Plan: papers.Plan{Phenomenon: start.Ref, StopWhen: "够了", Searched: []papers.RefOrText{{Text: "合成检索"}}, NextTest: papers.NextTest{What: "再看一次"}, Explanations: []papers.Explanation{{ID: "a", Text: "解释d3"}}}})
	must(t, e)
	now, e := filepath.Glob(in("intents") + "/i-*.json")
	must(t, e)
	for _, name := range now {
		if !slices.Contains(names, name) {
			back = d.away(t, name)
		}
	}
	if v = d.see(t, t01); !v.tells("intents") || v.nodes[Key{Direction, "d3"}] == nil {
		t.Errorf("one intent is gone: %+v", v.Problems)
	}
	back()
	if v = d.see(t, t01); len(v.Problems) != 0 {
		t.Errorf("all is back: %+v", v.Problems)
	}
	// Nothing but its intent speaks of the start of this one.
	alone := refs.Study{ID: "t03", Synthetic: true}
	_, e = l.SaveStart(alone, me, papers.StartRequest{RequestID: "s", Kind: "question", Original: "只有起点"})
	must(t, e)
	d.away(t, d.work+"/starts/"+alone.Dir())
	if v = d.see(t, alone); v.nodes[root] == nil || !v.tells("starts") {
		t.Errorf("a study is lost with its start: %+v", v.Problems)
	}
	mine, e := filepath.Glob(d.work + "/intents/" + alone.Dir() + "/i-*.json")
	must(t, e)
	d.spoil(t, mine[0])
	if v = d.see(t, alone); v.nodes[root] == nil || !v.tells("intents") {
		t.Errorf("and its intent is damaged: %+v", v.Problems)
	}
	if v = d.see(t, refs.Study{ID: "t02"}); len(v.nodes) != 0 || len(v.Problems) != 0 {
		t.Errorf("a study without a start: %+v", v.Problems)
	}
}
