package jobs

import (
	"errors"
	"os"
	"reflect"
	"testing"
)

// The versions that work went by are known to each program in a workspace, also of the
// work that another one let out meanwhile, and as far as anything still tells them.
func TestUses(t *testing.T) {
	dir := t.TempDir()
	must(t, errors.Join(os.Mkdir(dir+"/work", 0700), os.Symlink("work", dir+"/same")))
	open := func(name string) *Store {
		root, e := os.OpenRoot(dir + "/" + name)
		must(t, e)
		t.Cleanup(func() { root.Close() })
		return &Store{Root: root}
	}
	one, other := open("work"), open("same") // two programs keep two tallies
	check := func(limits int, unread []string, policies map[string]int) {
		t.Helper()
		want := Uses{Policies: policies, Limits: limits, Unread: unread}
		for range 2 {
			for _, s := range []*Store{one, other} {
				if got, e := s.Uses(); e != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("%+v, want %+v, %v", got, want, e)
				}
			}
		}
	}
	check(0, nil, map[string]int{})
	let := func(s *Store, task string, kind StudyKind, request string, version, limits int) string {
		t.Helper()
		if _, e := s.Root.Lstat("tasks/" + task); e != nil && kind != Unsaid {
			must(t, s.Locked(func() error { return s.Task(Task{ID: task, Study: "s", Synthetic: kind, Channel: "a"}) }))
		}
		s.Reserve = func(j *Job) error {
			return s.SaveLocked(j.dir()+"commitment.json", map[string]int{"budget_version": limits})
		}
		j, e := s.Dispatch(Binding{RequestID: request, TaskID: task, StepKey: request, OriginStep: request, Kind: "model_turn", ContextID: "c", ContextSHA256: "d", Executor: "x", GrantIDs: []string{"g"}, PolicyVersion: version})
		must(t, e)
		return j.ID
	}
	let(one, "practice", Synthetic, "a", 2, 1)
	check(1, nil, map[string]int{"s@synthetic": 2})
	b := let(other, "practice", Synthetic, "b", 3, 4)
	let(one, "real", Real, "c", 1, 2)
	check(4, nil, map[string]int{"s@synthetic": 3, "s@real": 1})
	let(other, "nameless", Unsaid, "d", 7, 0)
	check(4, nil, map[string]int{"s@synthetic": 3, "s@real": 1, "": 7})

	// The log goes, and with it one record after another of the work.
	must(t, one.Root.Remove("events.jsonl"))
	check(4, nil, map[string]int{"s@synthetic": 3, "s@real": 1, "": 7})
	let(other, "real", Real, "e", 5, 3) // begins a shorter one
	check(4, nil, map[string]int{"s@synthetic": 3, "s@real": 5, "": 7})
	must(t, one.Root.WriteFile("jobs/"+b+"/job.json", []byte("{"), 0600))
	tallies.Clear()
	check(4, nil, map[string]int{"s@synthetic": 3, "s@real": 5, "": 7})
	must(t, one.Root.Remove("requests/b.json"))
	tallies.Clear()
	check(4, []string{b}, map[string]int{"s@synthetic": 2, "s@real": 5, "": 7})
}
