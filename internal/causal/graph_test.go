package causal

import (
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// An arrow that is drawn again under the name of one that went away is another
// arrow, whichever operation does it.
func TestReusedEdgeName(t *testing.T) {
	l := fixture(t)
	m := blankModel("story")
	for _, id := range []string{"speed", "resp", "warmth", "urgency", "trust"} {
		m.Nodes = append(m.Nodes, l.node(id))
	}
	m.Edges = []Edge{Edge{ID: "resp-speed", From: "speed", To: "resp"}.filled()}
	for _, id := range []string{"urgency", "trust"} {
		m = l.apply(t, m, "add_moderation", object{"node": id, "edge": "resp-speed"})[0]
	}
	m = l.apply(t, m, "add_joint", object{"moderations": []string{"w-urgency", "w-trust"}})[0]
	out, changes, err := Apply(at(m), op(t, "reverse_edge", object{"edge": "resp-speed"}))
	must(t, err)
	now := out[0]
	if e := now.edge("resp-speed"); e == nil || e.From != "resp" {
		t.Fatal("the name is not used again, so this shows nothing")
	}
	for _, id := range []string{"w-urgency", "w-trust"} {
		if w := now.moderation(id); w.Status != Pending || w.Target != nil || w.Was == nil || *w.Was != "resp-speed" {
			t.Fatalf("%+v", w)
		}
	}
	equal(t, now.Joints[0].Status, Invalid)
	equal(t, changes[0], []Change{{Changed, Element{"edge", "resp-speed"}}, {Invalid, Element{"joint", "joint"}},
		{Pending, Element{"moderation", "w-trust"}}, {Pending, Element{"moderation", "w-urgency"}}})
	b := book{}
	for _, n := range now.Nodes {
		b[n.ID] = entry{Node: n}
	}
	equal(t, equations(now, b)[0].names(), []string{"resp"})

	// The same with the arrows of a mediator, of a role and of a fork.
	chain := blankModel("story")
	chain.Nodes = m.Nodes
	chain.Edges = []Edge{Edge{ID: "speed-resp", From: "speed", To: "warmth"}.filled(), Edge{ID: "out", From: "warmth", To: "resp"}.filled()}
	chain = l.apply(t, chain, "add_moderation", object{"node": "trust", "edge": "speed-resp"})[0]
	for name, next := range map[string]Model{
		"mediator": l.apply(t, chain, "remove_mediator", object{"in_edge": "speed-resp", "out_edge": "out", "restore_direct": true})[0],
		"role":     l.apply(t, chain, "to_moderator", object{"node": "warmth", "in_edge": "speed-resp", "out_edge": "out", "target": object{"from": "speed", "to": "resp"}})[0],
	} {
		if e, w := next.edge("speed-resp"), next.moderation("w-trust"); e == nil || e.To != "resp" || w.Status != Pending || *w.Was != "speed-resp" {
			t.Errorf("%s: %+v", name, next.Moderations)
		}
	}
	split := blankModel("story")
	split.Nodes = m.Nodes
	split.Edges = []Edge{Edge{ID: "speed-warmth", From: "speed", To: "resp"}.filled()}
	split = l.apply(t, split, "add_moderation", object{"node": "trust", "edge": "speed-warmth"})[0]
	for _, next := range l.apply(t, split, "fork_order", object{"edge": "speed-warmth", "mediators": []any{"warmth", l.node("ability")}, "keep_direct": false}) {
		if w := next.moderation("w-trust"); w.Status != Pending {
			t.Errorf("%s: %+v", next.ID, w)
		}
	}
}

// watched is a model with what the researcher chose for it: the two ends that
// each moderation was put on, and the treatments that were named.
type watched struct {
	Model
	chosen map[string][2]string
	focal  map[string]string
}

func (w watched) copy(m Model) watched { return watched{m, maps.Clone(w.chosen), maps.Clone(w.focal)} }

// settle forgets the choices whose arrow is gone, and checks all others.
func (w watched) settle(t *testing.T, said string) {
	t.Helper()
	for id, ends := range w.chosen {
		if w.between(ends[0], ends[1]) == nil || w.moderation(id) == nil {
			delete(w.chosen, id)
		}
	}
	for y, x := range w.focal {
		if w.between(x, y) == nil {
			delete(w.focal, y)
		}
	}
	for _, x := range w.Moderations {
		ends, ok := w.chosen[x.ID]
		if (x.Status == Active) != ok {
			t.Fatalf("after %s: %+v, chosen %v", said, x, ends)
		}
		if e := x.Target; ok && (w.edge(*e).From != ends[0] || w.edge(*e).To != ends[1]) {
			t.Fatalf("after %s: %s is on %+v and not on %v", said, x.ID, w.edge(*e), ends)
		}
	}
	for y, x := range w.Focal {
		if named, ok := w.focal[y]; (x != nil) != ok || ok && *x != named {
			t.Fatalf("after %s: the treatment of %s", said, y)
		}
	}
	for _, j := range w.Joints {
		if j.Status == Active && !w.joinable(j.Moderations) {
			t.Fatalf("after %s: %+v", said, j)
		}
	}
}

// Whatever is done to a graph, an active moderation is on the very arrow that
// the researcher put it on.
func TestRandomOperations(t *testing.T) {
	l := fixture(t)
	names := []string{"speed", "resp", "intent", "warmth", "urgency"}
	done := map[string]int{}
	for seed := range uint64(1500) {
		r := rand.New(rand.NewPCG(seed, 1))
		pick := func(list []string) string { return list[r.IntN(len(list))] }
		m := blankModel("story")
		for _, id := range names {
			m.Nodes = append(m.Nodes, l.node(id))
		}
		w := watched{m, map[string][2]string{}, map[string]string{}}
		past := []watched{w}
		for range 25 {
			edges, mods := []string{"none"}, []string{"none"}
			for _, e := range w.Edges {
				edges = append(edges, e.ID)
			}
			for _, x := range w.Moderations {
				mods = append(mods, x.ID)
			}
			a, b, c, e, meets := pick(names), pick(names), pick(names), pick(edges), []string{"none"}
			x, y := w.edge(e), w.edge(pick(edges))
			for _, o := range w.Edges {
				if x != nil && o.From == x.To {
					meets = append(meets, o.ID)
				}
			}
			from, to, by, mod := b, c, a, pick(mods)
			if y != nil {
				from, to = y.From, y.To
			}
			pair := []string{mod, pick(mods)}
			if chosen := w.moderation(mod); chosen != nil {
				by = chosen.Moderator
				for _, o := range w.Moderations {
					if o.ID != mod && o.Status == Active && chosen.Status == Active && *o.Target == *chosen.Target {
						pair[1] = o.ID
					}
				}
			}
			middle := a
			if x != nil {
				middle = x.To
			}
			all := map[string]object{
				// An arrow may carry any name, also one that fits another arrow.
				"add_edge":          {"edge": Edge{ID: pick(names) + "-" + pick(names), From: a, To: b, Evidence: []Evidence{}}},
				"remove_edge":       {"edge": e},
				"reverse_edge":      {"edge": e},
				"insert_mediator":   {"edge": e, "node": a, "keep_direct": r.IntN(2) == 0},
				"remove_mediator":   {"in_edge": e, "out_edge": pick(meets), "restore_direct": r.IntN(2) == 0},
				"add_moderation":    {"node": a, "edge": e},
				"remove_moderation": {"moderation": pick(mods)},
				"retarget":          {"moderation": pick(mods), "edge": e},
				"to_mediator":       {"moderation": mod, "node": by, "from": from, "to": to, "keep_direct": r.IntN(2) == 0},
				"to_moderator":      {"node": middle, "in_edge": e, "out_edge": pick(meets), "target": object{"from": b, "to": c}},
				"add_joint":         {"moderations": pair},
				"set_focal":         {"outcome": a, "node": b},
				"fork_order":        {"edge": e, "mediators": []any{a, b}, "keep_direct": r.IntN(2) == 0},
				"restore":           {"version": 1 + r.IntN(len(past))},
				"replace":           {},
			}
			// Those that need a moderation, or two on one arrow, come up more often.
			kind := pick(append(slices.Sorted(maps.Keys(all)), "add_moderation", "add_moderation", "add_moderation", "add_moderation", "add_joint", "add_joint", "retarget", "to_moderator"))
			said := op(t, kind, all[kind])
			if kind == "replace" {
				if x == nil {
					continue
				}
				// The same arrow under the same name, drawn anew.
				said = op(t, "batch", object{"ops": []Op{op(t, "remove_edge", object{"edge": e}), op(t, "add_edge", object{"edge": *x})}})
			}
			base := at(w.Model)
			base.Ref.Version = len(past) + 1
			base.Past = func(version int) (Model, error) { return past[version-1].Model, nil }
			out, changes, err := Apply(base, said)
			if err != nil {
				var no *library.Refused
				if !errors.As(err, &no) {
					is(t, err, refs.ErrInvalid)
				}
				continue
			}
			done[kind]++
			i := r.IntN(len(out))
			next := w.copy(out[i])
			switch kind {
			case "restore":
				old := past[all[kind]["version"].(int)-1]
				next = old.copy(out[i])
			case "add_moderation", "to_moderator", "retarget":
				id, target := "", next.edge(e)
				if kind == "to_moderator" {
					target = next.between(b, c)
				}
				if kind == "retarget" {
					id = all[kind]["moderation"].(string)
				} else {
					id = next.Moderations[len(next.Moderations)-1].ID
				}
				next.chosen[id] = [2]string{target.From, target.To}
			case "set_focal":
				next.focal[a] = b
			case "replace":
				old := x
				maps.DeleteFunc(next.chosen, func(_ string, ends [2]string) bool { return ends == [2]string{old.From, old.To} })
				if next.focal[old.To] == old.From {
					delete(next.focal, old.To)
				}
			}
			next.settle(t, fmt.Sprintf("seed %d %s", seed, said))
			// Nothing happens silently.
			old, now, listed := w.elements(), next.elements(), map[Element]bool{}
			for _, c := range changes[i] {
				listed[c.Element] = true
			}
			for e := range old {
				if listed[e] == (text(t, old[e]) == text(t, now[e])) {
					t.Fatalf("seed %d %s: %v is not told right", seed, said, e)
				}
			}
			past, w = append(past, w), next
		}
	}
	for _, kind := range []string{"add_edge", "remove_edge", "reverse_edge", "insert_mediator", "remove_mediator", "add_moderation", "retarget", "to_mediator", "to_moderator", "add_joint", "set_focal", "fork_order", "restore", "replace"} {
		if done[kind] < 5 {
			t.Errorf("%s was tried only %d times", kind, done[kind])
		}
	}
}
