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
	var unpriced []string
	check := func(limits int, unread []string, policies map[string][]int) {
		t.Helper()
		want := Uses{Policies: policies, Limits: limits, Unread: unread, Unpriced: unpriced}
		for range 2 {
			for _, s := range []*Store{one, other} {
				if got, e := s.Uses(); e != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("%+v, want %+v, %v", got, want, e)
				}
			}
		}
	}
	check(0, nil, map[string][]int{})
	let := func(s *Store, task string, kind StudyKind, request string, version, limits int) string {
		t.Helper()
		if _, e := s.Root.Lstat("tasks/" + task); e != nil && kind != Unsaid {
			must(t, s.Locked(func() error { return s.Task(Task{ID: task, Study: "s", Synthetic: kind, Channel: "a"}) }))
		}
		s.Reserve = func(j *Job) error {
			return s.SaveLocked(j.dir()+"commitment.json", stake{Schema: "ariadne.commitment/v1", JobID: j.ID, Version: limits})
		}
		j, e := s.Dispatch(Binding{RequestID: request, TaskID: task, StepKey: request, OriginStep: request, Kind: "model_turn", ContextID: "c", ContextSHA256: "d", Executor: "x", GrantIDs: []string{"g"}, PolicyVersion: version})
		must(t, e)
		return j.ID
	}
	let(one, "practice", Synthetic, "a", 2, 1)
	check(1, nil, map[string][]int{"s@synthetic": {2}})
	b := let(other, "practice", Synthetic, "b", 3, 4)
	let(one, "real", Real, "c", 1, 2)
	check(4, nil, map[string][]int{"s@synthetic": {2, 3}, "s@real": {1}})
	let(other, "nameless", Unsaid, "d", 7, 0)
	check(4, nil, map[string][]int{"s@synthetic": {2, 3}, "s@real": {1}, "": {7}})

	// The log goes, and with it one record after another of the work.
	must(t, one.Root.Remove("events.jsonl"))
	check(4, nil, map[string][]int{"s@synthetic": {2, 3}, "s@real": {1}, "": {7}})
	let(other, "real", Real, "e", 5, 3) // begins a shorter one
	all := map[string][]int{"s@synthetic": {2, 3}, "s@real": {1, 5}, "": {7}}
	check(4, nil, all)
	job := "jobs/" + b + "/job.json"
	whole, e := one.Root.ReadFile(job)
	must(t, e)
	must(t, one.Root.WriteFile(job, []byte("{"), 0600))
	tallies.Clear()
	check(4, nil, all)
	must(t, one.Root.Remove("requests/b.json"))
	tallies.Clear()
	check(4, nil, all) // it has not ended, and that is on record too
	must(t, one.Root.Remove("active/"+b))
	tallies.Clear()
	without := map[string][]int{"s@synthetic": {2}, "s@real": {1, 5}, "": {7}}
	check(4, []string{b}, without)
	held, e := one.Root.ReadFile("jobs/" + b + "/commitment.json")
	must(t, e)
	for _, damage := range []func(string) error{one.Root.Remove, func(name string) error { return one.Root.WriteFile(name, []byte("null"), 0600) }} {
		must(t, damage("jobs/"+b+"/commitment.json"))
		tallies.Clear()
		unpriced = []string{b}
		check(3, []string{b}, without)
	}
	// If only what was set aside is gone, a copy of it says the version.
	must(t, errors.Join(one.Root.WriteFile(job, whole, 0600), one.Root.Remove("jobs/"+b+"/commitment.json")))
	must(t, one.Root.MkdirAll("budget/reservations", 0700))
	must(t, one.Root.WriteFile("budget/reservations/"+b+".json", []byte(`{"budget_version":4,"study":"s"}`), 0600))
	tallies.Clear()
	unpriced = nil
	check(4, nil, all)
	must(t, one.Root.RemoveAll("budget"))
	// Once they are mended nothing is in doubt, without another start.
	must(t, errors.Join(one.Root.WriteFile(job, whole, 0600), one.Root.WriteFile("jobs/"+b+"/commitment.json", held, 0600)))
	check(4, nil, all)

	// The log does not tell when work got what was set aside for it.
	cut := errors.New("cut")
	one.Fault = func(at string) error {
		if at == "cost-reserved" {
			return cut
		}
		return nil
	}
	reserve := func(j *Job) error {
		_, e := one.Uses() // the budget looks before it sets anything aside
		return errors.Join(e, one.SaveLocked(j.dir()+"commitment.json", stake{Schema: "ariadne.commitment/v1", JobID: j.ID, Version: 9}))
	}
	one.Reserve = reserve
	if _, e := one.Dispatch(Binding{RequestID: "f", TaskID: "real", StepKey: "f", OriginStep: "f", Kind: "model_turn", ContextID: "c", ContextSHA256: "d", Executor: "x", GrantIDs: []string{"g"}, PolicyVersion: 6}); !errors.Is(e, cut) {
		t.Fatal(e)
	}
	for _, s := range []*Store{one, other} {
		if got, e := s.Uses(); e != nil || got.Limits != 9 {
			t.Fatal("does not know the last one", got, e)
		}
	}
}
