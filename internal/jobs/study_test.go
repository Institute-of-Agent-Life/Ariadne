package jobs

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestStudyKind(t *testing.T) {
	for text, want := range map[string]StudyKind{`{}`: Unsaid, `{"synthetic":true}`: Synthetic, `{"synthetic":false}`: Real} {
		var x struct {
			Synthetic StudyKind `json:"synthetic,omitzero"`
		}
		must(t, json.Unmarshal([]byte(text), &x))
		if again, e := json.Marshal(x); x.Synthetic != want || e != nil || string(again) != text {
			t.Error(text, x, string(again), e)
		}
	}
	for _, text := range []string{`null`, `"true"`, `1`, `"real"`} {
		var k StudyKind
		if json.Unmarshal([]byte(text), &k) == nil {
			t.Error("accepted", text, k)
		}
	}
}

// earlier stores a task as it was done before the kind of a study was recorded.
func (s *Store) earlier(t *testing.T, x Task) []byte {
	t.Helper()
	x.Synthetic = Unsaid
	b := s.unchecked(t, x)
	if strings.Contains(string(b), "synthetic") {
		t.Fatal(string(b))
	}
	return b
}

// unchecked stores a task as it was done before it was compared with anything.
func (s *Store) unchecked(t *testing.T, x Task) []byte {
	t.Helper()
	file := "tasks/" + x.ID + "/task.json"
	must(t, s.Locked(func() error { return errors.Join(s.Emit("task", x.ID, "", x), s.project(file, x)) }))
	b, e := s.Root.ReadFile(file)
	must(t, e)
	return b
}

// nothing is the work of a job that has nothing to do.
func (s *Store) nothing(j *Job) error {
	return errors.Join(s.Accept(j.ID, "p"), s.FinishExternal(j.ID, Receipt{Outcome: "succeeded"}), s.Settle(j.ID, "p", 0))
}

// send runs one job in a task.
func (s *Store) send(task string, more func(*Binding)) error {
	b := turn("send-" + rand.Text())
	b.TaskID, b.Executor = task, "model"
	if more != nil {
		more(&b)
	}
	_, e := s.ExecuteExternal(b, s.nothing)
	return e
}

// A new task says which kind of study it is for before anything is stored.
func TestNewTaskSaysItsKind(t *testing.T) {
	s := setup(t)
	x := Task{ID: "task", Study: "study", Branch: "main"}
	unsaid := func(e error) {
		t.Helper()
		if !errors.Is(e, ErrUnverified) || !strings.Contains(e.Error(), "task") || !strings.Contains(e.Error(), "synthetic") {
			t.Fatal(e)
		}
		if _, e := s.Root.Lstat("tasks/task/task.json"); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("stored", e)
		}
	}
	unsaid(s.Locked(func() error { return s.Task(x) }))
	unsaid(s.Locked(func() error { _, _, e := s.Begin(turn("one"), x, "", 0, nil); return e }))
	if log, e := s.Read(&Cursor{}); e != nil || len(log) != 0 {
		t.Fatal(log, e)
	}
	x.Synthetic = Real
	s.tasks(t, x, x)
	x.Synthetic = Synthetic
	if e := s.Locked(func() error { return s.Task(x) }); !errors.Is(e, ErrConflict) {
		t.Fatal("changed its study", e)
	}
	// Work without a study has nothing to say.
	s.tasks(t, Task{ID: "none"})
}

// A request that is sent again returns its job only to the task that it came from.
// One from before the kind was recorded is the same with either.
func TestResentForTwin(t *testing.T) {
	for _, stored := range []StudyKind{Real, Synthetic, Unsaid} {
		s := setup(t)
		x := Task{ID: "task", Study: "study", Synthetic: stored, Branch: "main"}
		if stored == Unsaid {
			s.earlier(t, x)
		}
		begin := func(kind StudyKind) (j *Job, e error) {
			x.Synthetic = kind
			return j, errors.Join(e, s.Locked(func() error { j, _, e = s.Begin(turn("one"), x, "", 0, nil); return e }))
		}
		first, e := begin(stored)
		must(t, e)
		for _, kind := range []StudyKind{Real, Synthetic} {
			again, e := begin(kind)
			if same := stored == Unsaid || kind == stored; same && (e != nil || again.ID != first.ID) || !same && !errors.Is(e, ErrConflict) {
				t.Error(stored, kind, again, e)
			}
		}
		must(t, s.Root.Remove("tasks/task/task.json"))
		if j, e := begin(stored); j != nil || !errors.Is(e, ErrUnverified) {
			t.Error(stored, "without the record of its task", j, e)
		}
	}
}

// A deferral on a branch leaves the branch of the same name in the other study
// with the same id alone, whichever of the two it is in.
func TestHeldTwins(t *testing.T) {
	for _, synthetic := range []bool{true, false} {
		s := setup(t)
		s.tasks(t, Task{ID: "task-true", Study: "study", Synthetic: Synthetic, Branch: "main"}, Task{ID: "task-false", Study: "study", Synthetic: Real, Branch: "main"},
			Task{ID: "side-true", Study: "study", Synthetic: Synthetic, Branch: "side"}, Task{ID: "side-false", Study: "study", Synthetic: Real, Branch: "side"})
		must(t, s.Locked(func() error {
			return s.write("proposals/p/proposal.json", map[string]any{"base": map[string]string{"branch": "main"}}, false)
		}))
		waits := map[bool]*Job{}
		for _, kind := range []bool{true, false} {
			b := turn(fmt.Sprint("waits-", kind))
			b.TaskID, b.Executor = fmt.Sprint("task-", kind), "model"
			j, e := s.Dispatch(b)
			must(t, e)
			waits[kind] = j
		}
		in := filled(record.Decision{RequestID: "hold", Study: record.Study{ID: "study", Synthetic: synthetic}, Kind: record.Defer, Hold: &record.Hold{Impact: record.Impact{Scope: "branch", ID: "main"}}})
		s.decideOn(t, in)
		must(t, s.Locked(func() error {
			list, e := s.HeldLocked(in.Decision)
			if len(list) != 1 || list[0].ID != waits[synthetic].ID {
				t.Error(synthetic, "lists", list, e)
			}
			return e
		}))
		for _, kind := range []bool{true, false} {
			for _, x := range []struct{ task, proposal string }{{"task-", ""}, {"side-", "p"}} {
				e := s.send(x.task+fmt.Sprint(kind), func(b *Binding) { b.Proposal = x.proposal })
				if held := errors.Is(e, ErrHeld); held != (kind == synthetic) || !held && e != nil {
					t.Error("decided for", synthetic, x.task, kind, e)
				}
			}
			// Where a proposal starts that is gone matters in that study only.
			e := s.send("side-"+fmt.Sprint(kind), func(b *Binding) { b.Proposal = "gone" })
			if unsure := errors.Is(e, ErrUnverified); unsure != (kind == synthetic) || !unsure && e != nil {
				t.Error("decided for", synthetic, "a lost proposal", kind, e)
			}
		}
	}
}

// A branch of one study can have the name of a proposal of the other. A decision on
// that branch neither lists nor stops nor refuses the work on the proposal.
func TestHeldResultTwins(t *testing.T) {
	for _, own := range []bool{true, false} {
		for _, synthetic := range []bool{true, false} {
			s := setup(t)
			s.tasks(t, Task{ID: "task", Study: "study", Synthetic: KindOf(own), Branch: "side"})
			must(t, s.Locked(func() error {
				return s.write("proposals/p/proposal.json", map[string]any{"base": map[string]string{"branch": "side"}}, false)
			}))
			in := filled(record.Decision{RequestID: "hold", Study: record.Study{ID: "study", Synthetic: synthetic}, Kind: record.Defer, Hold: &record.Hold{Impact: record.Impact{Scope: "branch", ID: "p"}}})
			on := func(b *Binding) { b.TaskID, b.Executor, b.Proposal = "task", "model", "p" }
			b := turn("running")
			on(&b)
			_, e := s.ExecuteExternal(b, func(j *Job) error {
				must(t, s.Accept(j.ID, "p"))
				s.decideOn(t, in)
				must(t, s.Locked(func() error {
					list, e := s.HeldLocked(in.Decision)
					if (len(list) == 1) != (own == synthetic) {
						t.Error(own, synthetic, "lists", list)
					}
					return errors.Join(e, s.StopHeldLocked())
				}))
				if j, e := s.Get(j.ID); e != nil || j.StopRequested != (own == synthetic) {
					t.Error(own, synthetic, "stopped", j, e)
				}
				return errors.Join(s.FinishExternal(j.ID, Receipt{Outcome: "succeeded"}), s.Settle(j.ID, "p", 0))
			})
			must(t, e)
			if e = s.send("task", on); errors.Is(e, ErrHeld) != (own == synthetic) || own != synthetic && e != nil {
				t.Error(own, synthetic, "sent", e)
			}
		}
	}
}

// A takeover reaches work on the same branch and selection, but not in the other
// study with the same id.
func TestTakeoverTwins(t *testing.T) {
	for _, kind := range []StudyKind{Synthetic, Real} {
		s := setup(t)
		task := Task{ID: "task", Study: "study", Synthetic: kind, Branch: "main"}
		same, twin := task, task
		same.ID, twin.ID, twin.Synthetic = "same", "twin", Synthetic+Real-kind
		s.tasks(t, task, same, twin)
		held, e := s.TakeOver("take", "task", "r", "researcher")
		must(t, e)
		if held.Synthetic != kind {
			t.Fatalf("%+v", held)
		}
		for name, want := range map[string]error{"task": ErrTaken, "same": ErrTaken, "twin": nil} {
			if e := s.send(name, nil); !errors.Is(e, want) {
				t.Error(kind, name, e)
			}
		}
	}
}

// A new task goes on with work of its own study only. Where the earlier task does
// not say its study or cannot be read, nobody knows of a contradiction.
func TestContinuedStudy(t *testing.T) {
	s := setup(t)
	s.tasks(t, Task{ID: "real", Study: "study", Synthetic: Real}, Task{ID: "none"})
	s.earlier(t, Task{ID: "old", Study: "study"})
	must(t, errors.Join(s.Root.MkdirAll("tasks/broken", 0700), s.Root.WriteFile("tasks/broken/task.json", []byte("{"), 0600)))
	for i, x := range []struct {
		from, study string
		kind        StudyKind
		refused     bool
	}{
		{"real", "study", Synthetic, true}, {"real", "another", Real, true}, {"old", "another", Real, true},
		{"real", "study", Real, false}, {"old", "study", Real, false}, {"old", "study", Synthetic, false}, {"none", "study", Real, false}, {"real", "", Unsaid, false},
		{"gone", "study", Real, false}, {"broken", "study", Real, false},
	} {
		next := Task{ID: fmt.Sprint("next-", i), Study: x.study, Synthetic: x.kind, ContinuesFrom: x.from}
		e := s.Locked(func() error { return s.Task(next) })
		_, missing := s.Root.Lstat("tasks/" + next.ID + "/task.json")
		if !x.refused && (e != nil || missing != nil) {
			t.Error(x, e, missing)
		}
		if x.refused && (!errors.Is(e, ErrConflict) || !strings.Contains(e.Error(), x.from) || !strings.Contains(e.Error(), next.ID) || !errors.Is(missing, os.ErrNotExist)) {
			t.Error(x, e, missing)
		}
	}
	// What is stored stays what it is when it is sent again.
	crossed := Task{ID: "crossed", Study: "study", Synthetic: Synthetic, ContinuesFrom: "real"}
	s.unchecked(t, crossed)
	s.tasks(t, crossed)
}

// A chain of tasks that is stored can lead into the other study. What is decided or
// taken over there reaches no work of this one, even if a task in between lacks its
// kind or cannot be read. Work that goes on in its own study stays bound.
func TestContinuedTwins(t *testing.T) {
	for _, own := range []StudyKind{Real, Synthetic} {
		twin := Synthetic + Real - own
		for _, x := range []struct {
			parent, there       StudyKind // of the tasks before, and where it is decided
			lost                bool      // the task in between
			branch, task, taken error
		}{
			{own, own, false, ErrHeld, ErrHeld, ErrTaken},
			{Unsaid, own, false, ErrUnverified, ErrHeld, ErrTaken},
			{own, own, true, ErrUnverified, ErrUnverified, ErrUnverified},
			{twin, twin, false, nil, nil, nil},
			{Unsaid, twin, false, nil, nil, ErrTaken}, // the task that is taken over is the same
			{twin, twin, true, nil, nil, nil},
		} {
			for how, want := range map[string]error{"branch": x.branch, "task": x.task, "taken": x.taken} {
				s := setup(t)
				for _, task := range []Task{{ID: "first", Synthetic: x.parent, Branch: "main"}, {ID: "mid", Synthetic: x.parent, Branch: "side", ContinuesFrom: "first"},
					{ID: "next", Synthetic: own, Branch: "side", ContinuesFrom: "mid"}} {
					task.Study = "study"
					s.unchecked(t, task)
				}
				if x.lost {
					must(t, s.Root.Remove("tasks/mid/task.json"))
				}
				must(t, s.send("next", nil))
				b := turn("running")
				b.TaskID, b.Executor = "next", "model"
				_, e := s.ExecuteExternal(b, func(j *Job) error {
					var asked error
					if how == "taken" {
						_, asked = s.TakeOver("take", "first", "r", "researcher")
					} else {
						at := map[string]string{"branch": "main", "task": "first"}[how]
						s.decideOn(t, filled(record.Decision{RequestID: "hold", Study: record.Study{ID: "study", Synthetic: x.there == Synthetic}, Kind: record.Defer, Hold: &record.Hold{Impact: record.Impact{Scope: how, ID: at}}}))
						asked = s.Locked(s.StopHeldLocked)
					}
					now, e := s.Get(j.ID)
					must(t, e)
					unsure := want == ErrUnverified
					if errors.Is(asked, ErrUnverified) != unsure || !unsure && asked != nil || now.StopRequested != (want != nil && !unsure) {
						t.Errorf("%v %+v %s: asked %v, stopped %v", own, x, how, asked, now.StopRequested)
					}
					return s.nothing(j)
				})
				must(t, e)
				if how == "taken" && want == ErrUnverified {
					continue // the takeover was refused
				}
				if e = s.send("next", nil); want == nil && e != nil || !errors.Is(e, want) {
					t.Errorf("%v %+v %s: sent %v", own, x, how, e)
				}
			}
		}
	}
}

// Where something tells the kind of the study of a task that does not say it, the task
// is one of that study to all who ask, and the file stays as it is.
func TestIdentifiedTask(t *testing.T) {
	for _, kind := range []StudyKind{Synthetic, Real} {
		for _, how := range []string{"held", "taken"} {
			s := setup(t)
			s.Identify = func(t Task) Task {
				if t.ID == "old" && t.Synthetic == Unsaid {
					t.Synthetic = Synthetic
				}
				return t
			}
			stored := s.earlier(t, Task{ID: "old", Study: "study", Branch: "main"})
			next := Task{ID: "next", Study: "study", Synthetic: kind, Branch: "main", ContinuesFrom: "old"}
			if e := s.Locked(func() error { return s.Task(next) }); errors.Is(e, ErrConflict) != (kind == Real) || kind == Synthetic && e != nil {
				t.Error(kind, "goes on", e)
			}
			next.ID, next.ContinuesFrom = "beside", ""
			s.tasks(t, next)
			asks, want := "beside", ErrTaken
			if how == "held" {
				asks, want = "old", ErrHeld
				s.decideOn(t, filled(record.Decision{RequestID: "hold", Study: record.Study{ID: "study", Synthetic: kind == Synthetic}, Kind: record.Defer, Hold: &record.Hold{Impact: record.Impact{Scope: "branch", ID: "main"}}}))
			} else {
				_, e := s.TakeOver("take", "old", "r", "researcher")
				must(t, e)
			}
			if kind == Real {
				want = nil
			}
			if e := s.send(asks, nil); !errors.Is(e, want) {
				t.Error(kind, how, e)
			}
			if b, e := s.Root.ReadFile("tasks/old/task.json"); e != nil || string(b) != string(stored) {
				t.Error("changed", string(b), e)
			}
		}
	}
}

// A task from before the kind was recorded stays as it is. It is read, repeated
// and recovered as before. Only a question whose answer depends on the kind has
// no answer, and says so.
func TestEarlierTask(t *testing.T) {
	s := setup(t)
	old := Task{ID: "old", Study: "study", Branch: "main", Goal: "goal", Channel: "local", By: "r"}
	stored := s.earlier(t, old)
	same := func() {
		t.Helper()
		if b, e := s.Root.ReadFile("tasks/old/task.json"); e != nil || string(b) != string(stored) {
			t.Fatal(string(b), e)
		}
	}
	for _, kind := range []StudyKind{Unsaid, Real, Synthetic} {
		again := old
		again.Synthetic = kind
		s.tasks(t, again)
		same()
		again.Goal = "another"
		if e := s.Locked(func() error { return s.Task(again) }); !errors.Is(e, ErrConflict) {
			t.Fatal(e)
		}
	}
	must(t, s.send("old", nil))
	must(t, s.Root.Remove("tasks/old/task.json"))
	must(t, s.Recover())
	same()

	untold := func(e error, task string) {
		t.Helper()
		if !errors.Is(e, ErrUnverified) || errors.Is(e, ErrHeld) || !strings.Contains(e.Error(), "任务 "+task+" ") || !strings.Contains(e.Error(), "synthetic") {
			t.Fatal(e)
		}
	}
	for i, x := range []struct{ scope, id, answer string }{
		{"branch", "main", "untold"}, {"branch", "side", "free"}, {"task", "old", "held"}, {"task", "other", "free"}, {"proposal", "p", "free"},
	} {
		id := s.hold(t, fmt.Sprint("hold-", i), x.scope, x.id)
		e := s.send("old", nil)
		switch x.answer {
		case "untold":
			untold(e, "old")
		case "held":
			if !errors.Is(e, ErrHeld) {
				t.Fatal(x, e)
			}
		default:
			if e != nil {
				t.Fatal(x, e)
			}
		}
		same()
		s.reopen(t, fmt.Sprint("reopen-", i), id)
	}

	// Taking it over does not need the kind, and neither does another branch.
	s.earlier(t, Task{ID: "older", Study: "study", Branch: "main"})
	s.tasks(t, Task{ID: "new", Study: "study", Synthetic: Synthetic, Branch: "main"}, Task{ID: "side", Study: "study", Synthetic: Synthetic, Branch: "side"})
	for range 2 {
		_, e := s.TakeOver("take", "old", "r", "researcher")
		must(t, e)
	}
	if list, e := s.Takeovers(); e != nil || len(list) != 1 || list[0].Synthetic != Unsaid {
		t.Fatal(list, e)
	}
	if e := s.send("old", nil); !errors.Is(e, ErrTaken) {
		t.Fatal(e)
	}
	must(t, s.send("side", nil))
	untold(s.send("new", nil), "old")
	untold(s.send("older", nil), "older")
	same()
	log, e := s.Read(&Cursor{})
	must(t, e)
	if n := len(slices.DeleteFunc(log, func(ev Event) bool { return ev.Type != "task" || ev.TaskID != "old" })); n != 1 {
		t.Fatal("registered again", n)
	}
}

// A search that does not say which study it is for is none.
func TestSearchSaysItsStudy(t *testing.T) {
	for text, want := range map[string]bool{`,"synthetic":true`: true, `,"synthetic":false`: true, `,"synthetic":null`: false, "": false} {
		args := []byte(`{"study":{"id":"s"` + text + `},"library":"one","query_sha256":"q","filters_sha256":"f","disciplines":["d"],"egress":"e","price":0}`)
		x, e := (&Job{Binding: Binding{Kind: LibrarySearch, Args: args, ArgumentsSHA256: sum(args)}}).Search()
		if (e == nil) != want || want && x.Owner() != (refs.Study{ID: "s", Synthetic: text == `,"synthetic":true`}) {
			t.Error(text, x.Study, e)
		}
	}
}
