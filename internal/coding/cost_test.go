package coding

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// With four times the cases an answer takes about four times the work, and it
// reads each file once. This test counts what the whole process allocates, so it
// does not run beside others.
func TestCosts(t *testing.T) {
	type answer struct {
		what string
		get  func(*Reader) error
	}
	measure := func(n int) (work []float64, files []int, what []string) {
		l := fresh(t)
		dataset := l.data(spread(n, "", nothing))
		definition := l.define(tone())
		all, judged, seen := []string{}, []Action{}, []Act{}
		for i := range n {
			name := fmt.Sprintf("i%02d", i)
			x := l.item(dataset, name)
			all = append(all, name)
			judged = append(judged, Action{Type: JudgedEvent, Item: x.ID, Labels: l.says(dataset, name, []string{"bad", "good"}[i%2])})
			seen = append(seen, Act{Item: x.ID, Type: SeenEvent})
		}
		set := l.dev(dataset, all...)
		x := l.proposes(dataset, &set, definition, "0.9", "bad", all...)
		for i := range seen {
			seen[i].Body = body(Seen{x, definition, "store:" + all[i]})
		}
		list, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, &set, definition, judged})
		must(t, err)
		l.line(dataset, &set, seen...)
		event := []refs.Ref{}
		l.read(func(r *Reader) error {
			for _, e := range list {
				ref, err := r.Event(e.ID)
				must(t, err)
				event = append(event, ref)
			}
			return nil
		})
		l.rules.list = event
		reads := map[string]int{}
		l.reads = func(file string) { reads[file]++ }
		for _, a := range []answer{
			{"cards", func(r *Reader) error { _, err := r.Cards(dataset); return err }},
			{"compare", func(r *Reader) error { _, err := r.Compare(dataset, &set, definition, "0.5"); return err }},
			{"disagreements", func(r *Reader) error { _, err := r.Disagreements(set, definition); return err }},
			{"hidden job", func(r *Reader) error { _, err := r.HiddenJob(me, "job-1"); return err }},
			{"references", func(r *Reader) error { _, err := r.References(set, definition); return err }},
			{"sets", func(r *Reader) error { _, err := r.Sets(); return err }},
			{"used", func(r *Reader) error { _, err := r.used(""); return err }},
		} {
			clear(reads)
			work = append(work, testing.AllocsPerRun(1, func() {
				must(t, l.Read(study, func(r *Reader) error { return a.get(r) }))
			}))
			files = append(files, len(reads))
			for file, times := range reads {
				if times != 2 { // since AllocsPerRun runs it once before
					t.Error(a.what, "reads", file, times, "times")
				}
			}
			what = append(what, a.what)
		}
		return work, files, what
	}
	small, few, what := measure(50)
	large, many, _ := measure(200)
	for i := range what {
		if large[i] > 5*small[i] || few[i] != many[i] || few[i] == 0 {
			t.Error(what[i], small[i], large[i], few[i], many[i])
		}
	}

	// Each set was drawn while those before it were closed, and asks for all of
	// them.
	sets := func(n int) (out []float64) {
		l := fresh(t)
		dataset := l.data(spread(n, "", nothing))
		for i := range n {
			_, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: Selection{Purposive: l.ids(fmt.Sprintf("i%02d", i))}})
			must(t, err)
		}
		for _, get := range []func(*Reader) error{
			func(r *Reader) error { _, err := r.Sets(); return err }, func(r *Reader) error { _, err := r.used(""); return err },
		} {
			out = append(out, testing.AllocsPerRun(1, func() { must(t, l.Read(study, get)) }))
		}
		return out
	}
	some, lots := sets(10), sets(40)
	for i := range some {
		if lots[i] > 7*some[i] {
			t.Error("many sets", some, lots)
		}
	}

	// A rule names a record with many captures, or each of them. Half of them do not
	// say when they were.
	allocated := func(f func()) float64 {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		f()
		runtime.ReadMemStats(&after)
		return float64(after.TotalAlloc - before.TotalAlloc)
	}
	captures := func(n int) (out []float64) {
		f := &Frame{Dataset: refs.Ref{ID: "d"}, of: map[string][]*Item{}}
		for i := range n {
			x := &Item{Record: "x", Version: 1, Capture: refs.Ref{Kind: "capture", ID: fmt.Sprint(i)}}
			if i%2 == 0 {
				x.EventAt = new(day("2025-05-01").Add(time.Duration(i) * time.Minute))
			}
			f.of["x"] = append(f.of["x"], x)
		}
		for _, each := range []bool{false, true} {
			d := &drawn{Draw: Draw{Datasets: []string{}}}
			out = append(out, allocated(func() {
				v := look([]*Frame{f}, edition{"x", 1})
				u, named := &used{frames: []*Frame{f}}, []refs.Ref{{}}
				if each {
					named = slices.Collect(maps.Keys(v.captures))
				}
				for _, capture := range named {
					o := origin{edition: edition{"x", 1}, capture: capture, shown: v}
					o.frames, o.when = v.of(capture)
					u.origins = append(u.origins, o)
				}
				near, err := u.near(&SetRequest{Role: Check, Selection: Selection{Time: TimeRule{Rule: "disjoint"}}})
				must(t, err)
				at := day("2025-05-01")
				equal(t, near(&at, false), true)
				equal(t, len(u.anew(u.origins, d).list), (n+1)/2) // since that set knew no dataset
				d.Datasets = []string{"d"}
				equal(t, len(u.anew(u.origins, d).list), 0)
			}))
		}
		return out
	}
	one, more := captures(1000), captures(4000)
	for i := range one {
		if more[i] > 5*one[i] {
			t.Error("many captures", one, more)
		}
	}

	// Labels that all come together, or one after another, in whichever order they
	// are written down.
	check := func(n int, kind, order string, wrong bool) (int, error) {
		m, ids := &Meaning{Statement: "很多标签"}, []string{}
		for i := range n {
			ids = append(ids, fmt.Sprint("l", i))
			m.Labels = append(m.Labels, Label{ID: ids[i], Role: Topic})
		}
		if m.Constraints = []Constraint{{kind, ids}}; kind == "chain" {
			m.Constraints = nil
			for i := range ids[1:] {
				m.Constraints = append(m.Constraints, Constraint{"implies", ids[i : i+2]})
			}
		}
		if wrong {
			m.Constraints = append(m.Constraints, Constraint{"exclusive", []string{ids[n/3], ids[n/2]}})
		} else {
			m.Labels = append(m.Labels, Label{ID: "alone", Role: Topic})
			m.Constraints = append(m.Constraints, Constraint{"exclusive", []string{"alone", ids[n-1]}})
		}
		switch order {
		case "reversed":
			slices.Reverse(m.Labels)
		case "shuffled":
			rand.New(rand.NewPCG(1, 1)).Shuffle(len(m.Labels), func(i, j int) { m.Labels[i], m.Labels[j] = m.Labels[j], m.Labels[i] })
		}
		steps, _ := m.clash()
		return steps, m.check()
	}
	for _, kind := range []string{"co_occur", "chain"} {
		for _, n := range []int{250, 1000, 10000} {
			space := []float64{}
			for _, order := range []string{"forward", "reversed", "shuffled"} {
				space = append(space, allocated(func() { check(n, kind, order, false) }))
				steps, err := check(n, kind, order, true)
				names(t, err, "constraints")
				if steps > 3*n {
					t.Error(kind, order, n, steps)
				}
				steps, err = check(n, kind, order, false)
				must(t, err)
				if steps > 3*n {
					t.Error(kind, order, n, steps)
				}
			}
			if slices.Max(space) > 1.2*slices.Min(space) || slices.Max(space) > 3000*float64(n) {
				t.Error(kind, n, space)
			}
		}
	}

	// Beyond the limit it takes no more space for the labels that are left. What
	// the list of constraints takes by itself is not counted.
	rest := func(n int) float64 {
		m, group := &Meaning{}, []string{}
		for i := range 2000 {
			m.Constraints = append(m.Constraints, Constraint{"implies", []string{fmt.Sprint(i), fmt.Sprint(i + 1)}})
		}
		for i := range n {
			group = append(group, fmt.Sprint("z", i))
		}
		m.Constraints = append(m.Constraints, Constraint{"co_occur", group})
		list := allocated(func() { m.clash() })
		for i := range 499 {
			m.Constraints = append(m.Constraints, Constraint{"exclusive", []string{"2000", fmt.Sprint("x", i)}})
		}
		m.Constraints = append(m.Constraints, Constraint{"exclusive", []string{"0", "z0"}})
		return allocated(func() { equal(t, first(m.clash()), longest+1) }) - list
	}
	if a, b := rest(100000), rest(400000); b > 1.1*a {
		t.Error("beyond the limit", a, b)
	}
}

func first[T any](x T, _ bool) T { return x }
