package coding

import (
	"fmt"
	"slices"
	"strings"
	"testing"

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

	// A thousand labels that all come together, or one after another.
	check := func(n int, kind string) float64 {
		m, ids := Meaning{Statement: "很多标签"}, []string{}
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
		return testing.AllocsPerRun(1, func() { must(t, m.check()) })
	}
	for _, kind := range []string{"co_occur", "chain"} {
		if small, large := check(250, kind), check(1000, kind); large > 5*small {
			t.Error(kind, small, large)
		}
	}
	m := Meaning{Labels: []Label{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}}, Constraints: []Constraint{{"implies", []string{"a", "b"}}, {"co_occur", []string{"b", "c"}}, {"implies", []string{"d", "a"}}}}
	for label, want := range map[string]string{"a": "a b c", "b": "b c", "c": "b c", "d": "a b c d"} {
		got := m.needed(label, m.brings())
		slices.Sort(got)
		equal(t, strings.Join(got, " "), want)
	}
}
