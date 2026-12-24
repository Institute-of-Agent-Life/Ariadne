package tree

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestActRefuses(t *testing.T) {
	t.Parallel()
	x := open(t, waiting())
	run := item(t, view(t, x), RunAuthorization)
	g, e := x.Global(study)
	must(t, e)
	shown := *g.SnapshotID
	past, soon := clock, clock.Add(time.Minute)
	files := hashes(t, x.Root.Name())
	for _, c := range []struct {
		name string
		by   refs.Actor
		a    Action
		want error
	}{
		{"an assistant", refs.Assistant("job", "seat"), Action{Kind: Archive, Target: p1.String()}, ErrIdentity},
		{"nobody", refs.Actor{}, Action{Kind: Archive, Target: p1.String()}, ErrIdentity},
		{"another kind", refs.Researcher(), Action{Kind: "adopt", Target: p1.String()}, ErrInvalid},
		{"no target", refs.Researcher(), Action{Kind: Archive}, ErrInvalid},
		{"no such node", refs.Researcher(), Action{Kind: Archive, Target: "run/none"}, ErrNotFound},
		{"not archived", refs.Researcher(), Action{Kind: Unarchive, Target: p1.String()}, ErrChanged},
		{"no version", refs.Researcher(), Action{Kind: KeepAll, Target: run.ID}, ErrInvalid},
		{"an old version", refs.Researcher(), Action{Kind: KeepAll, Target: run.ID, SourceVersion: "old"}, ErrChanged},
		{"no such item", refs.Researcher(), Action{Kind: KeepAll, Target: "item-none", SourceVersion: run.Version}, ErrNotFound},
		{"later without a time", refs.Researcher(), Action{Kind: Later, Target: run.ID, SourceVersion: run.Version}, ErrInvalid},
		{"later than now", refs.Researcher(), Action{Kind: Later, Target: run.ID, SourceVersion: run.Version, Until: &past}, ErrInvalid},
		{"keep with a time", refs.Researcher(), Action{Kind: KeepAll, Target: run.ID, SourceVersion: run.Version, Until: &soon}, ErrInvalid},
		{"no snapshot", refs.Researcher(), Action{Kind: Viewed}, ErrInvalid},
		{"no such snapshot", refs.Researcher(), Action{Kind: Viewed, Snapshot: "view-none"}, ErrNotFound},
		{"a node that is no lane", refs.Researcher(), Action{Kind: Viewed, Snapshot: shown, Scope: []Key{{Run, "none"}}}, ErrNotFound},
	} {
		c.a.RequestID = "r"
		if _, e := x.Act(study, c.by, c.a); !errors.Is(e, c.want) {
			t.Errorf("%s: %v", c.name, e)
		}
	}
	if _, e = x.Act(study, refs.Researcher(), Action{Kind: Archive, Target: p1.String()}); !errors.Is(e, ErrInvalid) {
		t.Error("no request id", e)
	}
	other := refs.Study{ID: study.ID}
	if _, e = x.Act(other, refs.Researcher(), Action{RequestID: "r", Kind: Viewed, Snapshot: shown}); !errors.Is(e, refs.ErrStudy) {
		t.Error("the snapshot of another study", e)
	}
	must(t, os.Remove(filepath.Join(x.Root.Name(), stateDir, other.Dir()+".lock")))
	unchanged(t, x.Root.Name(), files)

	name := filepath.Join(x.Root.Name(), snapshotFile(shown))
	raw, e := os.ReadFile(name)
	must(t, e)
	must(t, os.WriteFile(name, []byte(strings.Replace(string(raw), `"logs":{`, `"logs":{"x":9`, 1)), 0600))
	if _, e = x.Act(study, refs.Researcher(), Action{RequestID: "r", Kind: Viewed, Snapshot: shown}); !errors.Is(e, ErrDamaged) {
		t.Error("a changed snapshot", e)
	}
}

func TestActAgain(t *testing.T) {
	t.Parallel()
	g := waiting()
	x := open(t, g)
	run := item(t, view(t, x), RunAuthorization)
	a := Action{RequestID: "r", Kind: KeepAll, Target: run.ID, SourceVersion: run.Version}
	first, e := x.Act(study, refs.Researcher(), a)
	must(t, e)
	// The answer got lost, and meanwhile the item is gone.
	g[Jobs].Duties, g[Proposals].Duties = nil, nil
	again, e := x.Act(study, refs.Researcher(), a)
	must(t, e)
	same(t, "again", again, first)
	a.SourceVersion = "other"
	if _, e = x.Act(study, refs.Researcher(), a); !errors.Is(e, ErrConflict) {
		t.Error("one request with two contents", e)
	}
	all, _, e := lines(x.Root, stateFile(study))
	must(t, e)
	if len(all) != 1 {
		t.Error(len(all), "lines")
	}
}

func TestStateLog(t *testing.T) {
	t.Parallel()
	x := open(t, waiting())
	name := filepath.Join(x.Root.Name(), stateFile(study))
	act(t, x, Action{Kind: Archive, Target: p1.String()})
	whole, e := os.ReadFile(name)
	must(t, e)

	// A line without its end was never confirmed. The next one takes its place.
	must(t, os.WriteFile(name, append(whole, `{"seq":2,"kind":"unarch`...), 0600))
	if v := view(t, x); v.nodes[p1].state != Archived || len(v.Problems) != 0 {
		t.Fatal("a torn line counts")
	}
	if r := act(t, x, Action{Kind: Unarchive, Target: p1.String()}); r.Seq != 2 {
		t.Fatal(r.Seq)
	}
	if v := view(t, x); v.nodes[p1].state != Open {
		t.Fatal(v.nodes[p1].state)
	}

	// Real research with the same id is another tree.
	other, e := x.Open(refs.Study{ID: study.ID})
	must(t, e)
	if other.state.archived[p1.String()] || len(other.state.archived) != 0 {
		t.Fatal("state of the synthetic study")
	}

	must(t, os.WriteFile(name, append(whole, "{}\n"...), 0600))
	v := view(t, x)
	if len(v.Problems) != 1 || v.Problems[0].Source != stateDir || v.nodes[p1].state != Archived {
		t.Fatalf("damage has to be told: %+v", v.Problems)
	}
	if _, e = x.Act(study, refs.Researcher(), Action{RequestID: "z", Kind: Unarchive, Target: p1.String()}); !errors.Is(e, ErrDamaged) {
		t.Error("wrote after damage", e)
	}
}

// A line that was confirmed and is lost, or the whole log, does not bring back what
// was before it.
func TestLostStateLines(t *testing.T) {
	t.Parallel()
	x := open(t, waiting())
	name := filepath.Join(x.Root.Name(), stateFile(study))
	act(t, x, Action{Kind: Archive, Target: p1.String()})
	one, e := os.ReadFile(name)
	must(t, e)
	act(t, x, Action{Kind: Unarchive, Target: p1.String()})
	both, e := os.ReadFile(name)
	must(t, e)
	for what, left := range map[string][]byte{"the last line": one, "all lines": {}, "the file": nil} {
		if must(t, os.Remove(name)); left != nil {
			must(t, os.WriteFile(name, left, 0600))
		}
		if v := view(t, x); len(v.Problems) != 1 || v.Problems[0].Source != stateDir {
			t.Errorf("%s: %+v", what, v.Problems)
		}
		if _, e = x.Act(study, refs.Researcher(), Action{RequestID: "z", Kind: Archive, Target: p1.String()}); !errors.Is(e, ErrDamaged) {
			t.Error(what, "wrote after damage", e)
		}
		must(t, os.WriteFile(name, both, 0600))
	}
	// A power cut between a line and its number leaves the number behind.
	end := filepath.Join(x.Root.Name(), endFile(stateFile(study)))
	must(t, os.WriteFile(end, []byte("1"), 0600))
	if v := view(t, x); len(v.Problems) != 0 {
		t.Errorf("%+v", v.Problems)
	}
	act(t, x, Action{Kind: Archive, Target: p1.String()})
	if raw, e := os.ReadFile(end); e != nil || string(raw) != "3" {
		t.Error(string(raw), e)
	}
	must(t, os.WriteFile(end, []byte("x"), 0600))
	if v := view(t, x); len(v.Problems) != 1 {
		t.Errorf("a number that is none: %+v", v.Problems)
	}
}

func TestActTogether(t *testing.T) {
	t.Parallel()
	x := open(t, waiting())
	var all sync.WaitGroup
	done := make(chan error, 8)
	for i := range 8 {
		all.Go(func() {
			_, e := x.Act(study, refs.Researcher(), Action{RequestID: fmt.Sprint("r", i%2), Kind: Archive, Target: p1.String()})
			done <- e
		})
	}
	all.Wait()
	close(done)
	refused := 0
	for e := range done {
		if errors.Is(e, ErrChanged) {
			refused++
		} else {
			must(t, e)
		}
	}
	list, _, e := lines(x.Root, stateFile(study))
	must(t, e)
	if len(list) != 1 || refused != 4 {
		t.Fatal(len(list), refused)
	}
}

// A workspace that came out of a handoff can be read and not written.
func TestReceived(t *testing.T) {
	t.Parallel()
	x := open(t, waiting())
	must(t, os.WriteFile(filepath.Join(x.Root.Name(), "relocation.json"), []byte("{}"), 0600))
	before := hashes(t, x.Root.Name())
	g, e := x.Global(study)
	must(t, e)
	if g.SnapshotID != nil || len(g.Lanes) != 1 {
		t.Fatalf("%+v", g)
	}
	if _, e = x.Act(study, refs.Researcher(), Action{RequestID: "r", Kind: Archive, Target: p1.String()}); e == nil {
		t.Error("wrote")
	}
	unchanged(t, x.Root.Name(), before)
	if _, e = os.Stat(filepath.Join(x.Root.Name(), stateDir)); !errors.Is(e, os.ErrNotExist) {
		t.Error(e)
	}
}

func TestSnapshotsExpire(t *testing.T) {
	t.Parallel()
	g := waiting()
	x := open(t, g)
	look := func(s refs.Study, seq int64) string {
		g[Jobs].Moments = []Moment{{Event: Receipt, Log: "l", Seq: seq}}
		v, e := x.Global(s)
		must(t, e)
		return *v.SnapshotID
	}
	other := refs.Study{ID: "other"}
	old, foreign, recent := look(study, 1), look(other, 1), look(study, 2)
	long := time.Now().Add(-snapshotAge - time.Hour)
	for _, id := range []string{old, foreign} {
		must(t, x.Root.Chtimes(snapshotFile(id), long, long))
	}
	stays := func(id string) bool { _, e := x.Root.Stat(snapshotFile(id)); return e == nil }
	last := look(study, 3)
	if stays(old) || !stays(foreign) || !stays(recent) || !stays(last) {
		t.Fatal(stays(old), stays(foreign), stays(recent), stays(last))
	}
}
