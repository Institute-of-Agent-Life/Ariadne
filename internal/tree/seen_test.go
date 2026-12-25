package tree

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Something about two branches is shown in the first one. Who looks at the other
// one has not seen it.
func TestSeenWhereShown(t *testing.T) {
	t.Parallel()
	g := given{Decisions: {}}
	g.part(Runs).Facts = []Fact{{Key: b1}, {Key: b2}}
	both := []Key{b1, b2}
	g[Decisions].Moments = []Moment{{Nodes: both, Event: Decision, Object: Key{Decision, "d1"}}}
	g.part(Jobs).Moments = []Moment{{Nodes: both, Event: Receipt, Log: "l", Seq: 4}, {Nodes: []Key{b2}, Event: Receipt, Log: "l", Seq: 9}}
	g.part(Night).Notices = []Notice{{Origin: Origin{ID: "n1"}, Nodes: both, Important: true}}
	x := open(t, g)
	news := func() (string, string) {
		t.Helper()
		all, e := x.Global(study)
		must(t, e)
		out := ""
		for _, l := range all.Lanes {
			out += fmt.Sprintf("%s %d %d;", l.Node.ID, len(l.News), len(l.Important))
		}
		return out, *all.SnapshotID
	}
	now, first := news()
	same(t, "news", now, "b1 2 1;b2 1 0;")
	act(t, x, Action{Kind: Viewed, Snapshot: first, Scope: []Key{b2}})
	now, _ = news()
	same(t, "the other branch was looked at", now, "b1 2 1;b2 0 0;")
	// This comes after the snapshot, and has a lower number than one that was seen.
	g[Jobs].Moments = append(g[Jobs].Moments, Moment{Nodes: []Key{b2}, Event: Receipt, Log: "l", Seq: 8}, Moment{Nodes: both, Event: Receipt, Log: "l", Seq: 10})
	g[Night].Notices = append(g[Night].Notices, Notice{Origin: Origin{ID: "n2"}, Nodes: both, Important: true})
	act(t, x, Action{Kind: Viewed, Snapshot: first, Scope: []Key{b1}})
	now, _ = news()
	same(t, "the old snapshot covers what it showed", now, "b1 1 1;b2 1 0;")

	// A notice that nobody was shown is not seen.
	g[Night].Notices = append(g[Night].Notices, Notice{Origin: Origin{ID: "n3"}, Nodes: []Key{b2}})
	_, last := news()
	act(t, x, Action{Kind: Viewed, Snapshot: last})
	g[Night].Notices[2].Important = true
	now, _ = news()
	same(t, "it became important", now, "b1 0 0;b2 0 1;")
}

// A line that lacks what its kind needs is damage. The lines before it count, and
// nothing is written behind it.
func TestIncompleteLines(t *testing.T) {
	t.Parallel()
	for name, line := range map[string]string{
		"viewed without what was seen": `{"seq":2,"request_id":"x","kind":"viewed","snapshot_id":"view-1","by":"researcher","at":"2025-05-02T00:00:00Z"}`,
		"later without a time":         `{"seq":2,"request_id":"x","kind":"later","target":"item-1","source_version":"v","by":"researcher","at":"2025-05-02T00:00:00Z"}`,
		"keep without a version":       `{"seq":2,"request_id":"x","kind":"keep_all","target":"item-1","by":"researcher","at":"2025-05-02T00:00:00Z"}`,
		"unarchive without a target":   `{"seq":2,"request_id":"x","kind":"unarchive","by":"researcher","at":"2025-05-02T00:00:00Z"}`,
		"another kind":                 `{"seq":2,"request_id":"x","kind":"adopt","target":"proposal/p1","by":"researcher","at":"2025-05-02T00:00:00Z"}`,
		"by nobody":                    `{"seq":2,"request_id":"x","kind":"unarchive","target":"proposal/p1","at":"2025-05-02T00:00:00Z"}`,
		"by an assistant":              `{"seq":2,"request_id":"x","kind":"unarchive","target":"proposal/p1","by":{"job":"j","seat":"s"},"at":"2025-05-02T00:00:00Z"}`,
		"at no time":                   `{"seq":2,"request_id":"x","kind":"unarchive","target":"proposal/p1","by":"researcher","at":"0001-01-01T00:00:00Z"}`,
		"a view in another line":       `{"seq":2,"request_id":"x","kind":"unarchive","target":"proposal/p1","seen":{"logs":{},"events":{},"objects":{}},"by":"researcher","at":"2025-05-02T00:00:00Z"}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			defer func() {
				if x := recover(); x != nil {
					t.Error(x)
				}
			}()
			x := open(t, waiting())
			file := filepath.Join(x.Root.Name(), stateFile(study))
			act(t, x, Action{Kind: Archive, Target: p1.String()})
			raw, e := os.ReadFile(file)
			must(t, e)
			must(t, os.WriteFile(file, append(raw, line+"\n"...), 0600))
			v := view(t, x)
			if v.nodes[p1].state != Archived || len(v.Problems) != 1 || v.Problems[0].Source != stateDir {
				t.Errorf("%s %+v", v.nodes[p1].state, v.Problems)
			}
			before := hashes(t, x.Root.Name())
			if _, e = x.Act(study, refs.Researcher(), Action{RequestID: "z", Kind: Unarchive, Target: p1.String()}); !errors.Is(e, ErrDamaged) {
				t.Error("wrote after damage", e)
			}
			unchanged(t, x.Root.Name(), before)
		})
	}
}

// Every member of what was seen has to be there. One that is gone would let events
// that were seen come back as news, or the other way round.
func TestIncompleteViews(t *testing.T) {
	t.Parallel()
	for _, scope := range [][]Key{nil, {p1}} {
		g := waiting()
		g[Jobs].Moments = []Moment{{Nodes: []Key{p1}, Event: Receipt, Log: "l", Seq: 4}}
		g[Decisions].Moments = []Moment{{Nodes: []Key{p1}, Event: Decision, Object: Key{Decision, "d1"}}}
		x := open(t, g)
		all, e := x.Global(study)
		must(t, e)
		act(t, x, Action{Kind: Viewed, Snapshot: *all.SnapshotID, Scope: scope})
		file := filepath.Join(x.Root.Name(), stateFile(study))
		whole, e := os.ReadFile(file)
		must(t, e)
		var line map[string]any
		check := func(name string, change func(line, seen map[string]any)) {
			t.Helper()
			must(t, json.Unmarshal(whole, &line))
			change(line, line["seen"].(map[string]any))
			raw := ordered(t, whole, line)
			if string(raw) == string(whole) {
				t.Fatal(name, "changes nothing")
			}
			must(t, os.WriteFile(file, raw, 0600))
			if v := view(t, x); len(v.Problems) != 1 || v.Problems[0].Source != stateDir || len(v.news()) != 2 {
				t.Errorf("%s: %+v", name, v.Problems)
			}
			for _, id := range []string{line["request_id"].(string), "z"} {
				if _, e = x.Act(study, refs.Researcher(), Action{RequestID: id, Kind: Viewed, Snapshot: *all.SnapshotID, Scope: scope}); !errors.Is(e, ErrDamaged) {
					t.Error(name, "wrote after damage", e)
				}
			}
			if now, e := os.ReadFile(file); e != nil || string(now) != string(raw) {
				t.Error(name, "changed the file", e)
			}
		}
		for _, name := range []string{"logs", "events", "objects"} {
			check(name+" is missing", func(_, seen map[string]any) { delete(seen, name) })
			check(name+" is null", func(_, seen map[string]any) { seen[name] = nil })
		}
		check("nothing in it", func(line, _ map[string]any) { line["seen"] = map[string]any{} })
		check("a list in it is null", func(_, seen map[string]any) { seen["objects"].(map[string]any)["decision"] = nil })
		if scope == nil {
			check("a number in it is null", func(_, seen map[string]any) { seen["logs"].(map[string]any)["l"] = nil })
		} else {
			check("a lane without its kind", func(line, _ map[string]any) { delete(line["scope"].([]any)[0].(map[string]any), "kind") })
		}
		must(t, os.WriteFile(file, whole, 0600))
		if v := view(t, x); len(v.Problems) != 0 || len(v.news()) != 0 {
			t.Errorf("%+v", v.Problems)
		}
	}
}

// ordered writes the members of a line in the order that they had before, so that
// nothing but the change is different.
func ordered(t *testing.T, whole []byte, line map[string]any) []byte {
	t.Helper()
	var write func(from json.RawMessage, now any) string
	write = func(from json.RawMessage, now any) string {
		m, ok := now.(map[string]any)
		if !ok {
			if list, ok := now.([]any); ok && len(list) == 1 {
				var was []json.RawMessage
				must(t, json.Unmarshal(from, &was))
				return "[" + write(was[0], list[0]) + "]"
			}
			raw, e := json.Marshal(now)
			must(t, e)
			return string(raw)
		}
		d := json.NewDecoder(strings.NewReader(string(from)))
		_, e := d.Token()
		must(t, e)
		out := []string{}
		for d.More() {
			name, e := d.Token()
			must(t, e)
			var was json.RawMessage
			must(t, d.Decode(&was))
			if x, ok := m[name.(string)]; ok {
				out = append(out, fmt.Sprintf("%q:%s", name, write(was, x)))
			}
		}
		return "{" + strings.Join(out, ",") + "}"
	}
	return []byte(write(whole, line) + "\n")
}

// A snapshot that was changed on disk is made again, and not handed out.
func TestDamagedSnapshot(t *testing.T) {
	t.Parallel()
	x := open(t, waiting())
	g, e := x.Global(study)
	must(t, e)
	name := filepath.Join(x.Root.Name(), snapshotFile(*g.SnapshotID))
	whole, e := os.ReadFile(name)
	must(t, e)
	for _, bad := range []string{"", "x" + string(whole), strings.Replace(string(whole), `"logs":{`, `"logs":{"x":9`, 1)} {
		must(t, os.WriteFile(name, []byte(bad), 0600))
		if g, e = x.Global(study); e != nil {
			t.Error(e)
			continue
		}
		if _, e = x.Act(study, refs.Researcher(), Action{RequestID: fmt.Sprint("r", requests.Add(1)), Kind: Viewed, Snapshot: *g.SnapshotID}); e != nil {
			t.Error("cannot be confirmed:", e)
		}
	}
}

// guard can change its mind, and is asked from several places at once.
type guard struct {
	sync.Mutex
	refuse map[string]bool
}

func (g *guard) Check(_ refs.Study, _ string, of refs.Ref) error {
	g.Lock()
	defer g.Unlock()
	if g.refuse[of.ID] {
		return errors.New("已撤权")
	}
	return nil
}

// The right to see an original ends at once, also for a view that is open.
func TestSightEnds(t *testing.T) {
	t.Parallel()
	g := shelf()
	k, gone := r1, on("passage", "open", 1)
	g[Runs].Problems = []Problem{{Source: Runs, Record: "passage/open", Reason: "损坏", Node: &k, Of: &gone}}
	x := open(t, g)
	who := &guard{refuse: map[string]bool{}}
	x.Access = who
	v := view(t, x)
	answers := func(v *View) []string {
		t.Helper()
		f, e := v.Search(Query{Sentence: "公开"})
		must(t, e)
		sum, e := v.Summary(r1)
		must(t, e)
		out := []string{}
		for _, a := range []any{f, v.Graph(), v.Pending(), sum, v.global()} {
			raw, e := json.Marshal(a)
			must(t, e)
			out = append(out, string(raw))
		}
		return out
	}
	for i, a := range answers(v) {
		if !strings.Contains(a, "passage/open") {
			t.Errorf("answer %d hides damage: %s", i, a)
		}
	}
	who.Lock()
	who.refuse["open"] = true
	who.Unlock()
	got := answers(v)
	never := shelf()
	control := open(t, never)
	control.Access = who
	want := answers(view(t, control))
	for i := range got {
		if strings.Contains(got[i], "passage/open") || strings.Contains(got[i], "公开的原句") || got[i] != want[i] {
			t.Errorf("answer %d\n got %s\nwant %s", i, got[i], want[i])
		}
	}
	if n := v.nodes[r1]; n.Problem != "" {
		t.Error("the node still tells of it", n.Problem)
	}
}

func TestSearchTogether(t *testing.T) {
	t.Parallel()
	x := open(t, shelf())
	x.Access = &guard{}
	v := view(t, x)
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			if f, e := v.Search(Query{Sentence: "原句"}); e != nil || len(f.Hits) == 0 {
				t.Error(f, e)
			}
			v.Graph()
			v.Pending()
			v.global()
		})
	}
	all.Wait()
}

// All that says which study a job belongs to has to agree, for each job by itself.
func TestStudyOfWork(t *testing.T) {
	t.Parallel()
	real := refs.Study{ID: study.ID}
	job := func(id, proposal, run string) *jobs.Job {
		j := &jobs.Job{ID: id, Exec: "started"}
		j.TaskID, j.Proposal, j.Kind = "task", proposal, "run"
		if run != "" {
			j.Receipt = &jobs.Receipt{Run: run}
		}
		return j
	}
	search := job("a", "", "")
	search.Kind, search.Proposal = jobs.LibrarySearch, ""
	asked := jobs.SearchBinding{Library: "one", QuerySHA256: "q", FiltersSHA256: "f", Disciplines: []string{"d"}, Egress: "e"}
	asked.Study.ID, asked.Study.Synthetic = study.ID, jobs.Real
	raw, e := json.Marshal(asked)
	must(t, e)
	search.Args, search.ArgumentsSHA256 = raw, fs.Hash(raw)
	for _, c := range []struct {
		name string
		all  []*jobs.Job
		want map[refs.Study]string
	}{
		{"all agree", []*jobs.Job{job("a", "ours", "ours")}, map[refs.Study]string{study: "a"}},
		{"the run is of the other study", []*jobs.Job{job("a", "ours", "theirs")}, nil},
		{"the proposal is of the other study", []*jobs.Job{job("a", "theirs", "ours")}, nil},
		{"each job by itself", []*jobs.Job{job("a", "", "ours"), job("b", "", "theirs"), job("c", "", "")}, map[refs.Study]string{study: "a c"}},
		{"a search says the other one itself", []*jobs.Job{search}, nil},
		{"in another order", []*jobs.Job{job("b", "", "theirs"), job("a", "", "ours")}, map[refs.Study]string{study: "a"}},
	} {
		for _, s := range []refs.Study{study, real} {
			x := &reading{study: s, told: map[Key]refs.Study{{Proposal, "ours"}: study, {Run, "ours"}: study, {Proposal, "theirs"}: real, {Run, "theirs"}: real},
				work: work{tasks: map[string]jobs.Task{"task": {ID: "task", Study: study.ID, Synthetic: jobs.Synthetic}}, last: map[string]*jobs.Job{}, at: map[string]string{}}}
			for _, j := range c.all {
				x.work.order = append(x.work.order, j.ID)
				x.work.last[j.ID] = j
			}
			var p Part
			x.jobParts(&p)
			got := []string{}
			for _, w := range p.Works {
				got = append(got, w.ID)
			}
			same(t, c.name, strings.Join(got, " "), c.want[s])
			if len(strings.Fields(c.want[study])) < len(c.all) && len(p.Problems) == 0 {
				t.Errorf("%s: nobody says that work was left out", c.name)
			}
		}
	}
}
