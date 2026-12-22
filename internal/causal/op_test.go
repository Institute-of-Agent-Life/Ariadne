package causal

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type object = map[string]any

func op(t testing.TB, kind string, members object) Op {
	t.Helper()
	x := maps.Clone(members)
	if x == nil {
		x = object{}
	}
	x["kind"] = kind
	return Op(text(t, x))
}

// translate writes an operation of the script with the whole elements that the
// operation itself has to carry.
func (l *lab) translate(t testing.TB, m Model, x object) Op {
	t.Helper()
	x = maps.Clone(x)
	kind := x["kind"].(string)
	delete(x, "kind")
	delete(x, "branch")
	node := func(id string) any {
		if m.node(id) != nil {
			return id
		}
		return l.node(id)
	}
	switch kind {
	case "fork_order":
		list := []any{}
		for _, id := range x["mediators"].([]any) {
			list = append(list, node(id.(string)))
		}
		x["mediators"] = list
	case "insert_mediator", "add_moderation", "add_control":
		x["node"] = node(x["node"].(string))
	case "remove_control":
		x = object{"control": "ctl-" + x["node"].(string)}
	case "redefine":
		x["fields"] = object{"measure": l.measure[x["column"].(string)]}
		delete(x, "column")
	case "add_edge":
		id := x["edge"].(string)
		from, to, _ := strings.Cut(id, "-")
		add := op(t, kind, object{"edge": Edge{ID: id, From: from, To: to, Expected: "?", Evidence: []Evidence{}}})
		if m.node(from) != nil {
			return add
		}
		return op(t, "batch", object{"ops": []Op{op(t, "add_node", object{"node": l.node(from)}), add}})
	}
	return op(t, kind, x)
}

func ids(list []Change, kind string) []string {
	out := []string{}
	for _, c := range list {
		if c.Kind == kind && c.Element.Kind != "node" {
			out = append(out, c.Element.ID)
		}
	}
	return sorted(out)
}

// at is a stored version in memory.
func at(m Model) At {
	ref := refs.Ref{Study: study, Kind: "model", ID: m.ID, Version: 1, SHA256: strings.Repeat("0", 64)}
	return At{Ref: ref, Model: m}
}

// TestReplay follows the whole script and compares every step with a result
// that another program worked out from the rules.
func TestReplay(t *testing.T) {
	l := fixture(t)
	s, err := script()
	must(t, err)
	base := l.base(t)
	made := map[string]Model{"base": decode[Model](t, base)}
	must(t, l.read(study, func(r *reader) error {
		for _, step := range s.Graph.Steps {
			want := s.Expected.Models[step.ID]
			from := At{Ref: base.Ref, Model: made[step.Parent]}
			p, _, err := r.impact(from, l.translate(t, from.Model, step.Op), library.Origin{})
			if err != nil {
				t.Fatal(step.ID, err)
			}
			branch := 0
			if x, ok := step.Op["branch"]; ok {
				branch = slices.Index([]string{"parallel", "serial_a", "serial_b"}, x.(string))
			}
			e := p.After[branch]
			made[step.ID] = e.Model

			equations, blocked := map[string][]string{}, []string{}
			for _, q := range e.Equations {
				equations[q.Outcome.Node] = q.names()
				blocked = append(blocked, q.blocked()...)
				if slices.Contains(q.Estimable.Reasons, "collinear") {
					blocked = append(blocked, "collinear")
				}
			}
			roles := map[string][]string{Mediator: {}, Moderator: {}, Controls: {}}
			for id, list := range e.Roles {
				for _, role := range list {
					if role != Plain {
						roles[role] = append(roles[role], id)
					}
				}
			}
			for _, list := range roles {
				slices.Sort(list)
			}
			pending := []string{}
			for _, x := range want.Pending {
				pending = append(pending, x.ID)
				if w := e.Model.moderation(x.ID); w == nil || *w.Was != x.Was || w.Target != nil {
					t.Errorf("%s: %+v", step.ID, w)
				}
			}
			slices.Sort(blocked)
			blocked = slices.Compact(blocked)
			i := slices.IndexFunc(e.Sample, func(x SampleChange) bool { return x.Outcome == "resp" })
			sample := e.Sample[i]
			exits := []string{}
			for _, x := range sample.Excluded {
				exits = append(exits, x.Key)
			}
			// The script stops a whole step for one blocked equation. The core
			// stops only the runs of that equation.
			rerun := e.Reruns[0]
			if len(blocked) > 0 {
				rerun.State, rerun.Options, rerun.Gap = NotExecutable, nil, nil
			}
			options := []string{}
			for _, o := range rerun.Options {
				options = append(options, o.Lever.Value)
			}
			for _, x := range []struct {
				name      string
				got, want any
			}{
				{"added", ids(e.Changes, Added), sorted(want.Added)},
				{"removed", ids(e.Changes, Removed), sorted(want.Removed)},
				{"pending", ids(e.Changes, Pending), sorted(pending)},
				{"equations", equations, want.Equations},
				{"roles", roles, want.Roles},
				{"blocked", blocked, sorted(want.Blocked)},
				{"retime", e.Retime, sorted(want.Retime)},
				{"proposal", rerun.State, want.Proposal},
				{"options", options, sorted(want.Options)},
				{"before", sample.Before, want.Before},
				{"after", sample.After, want.After},
				{"excluded", sorted(exits), sorted(want.Excluded)},
				{"readmitted", sorted(sample.Readmitted), sorted(want.Readmitted)},
			} {
				if a, b := text(t, x.got), text(t, x.want); a != b {
					t.Errorf("%s %s:\ngot  %s\nwant %s", step.ID, x.name, a, b)
				}
			}
			if (want.Gap == nil) != (rerun.Gap == nil) {
				t.Errorf("%s gap: %+v", step.ID, rerun.Gap)
			} else if want.Gap != nil {
				equal(t, [][]string{rerun.Gap.Missing, rerun.Gap.Extra}, [][]string{list(sorted(want.Gap.Missing_Terms)), list(sorted(want.Gap.Extra_Terms))})
			}
		}
		return nil
	}))
}

// story builds the graph with both moderators in memory.
func (l *lab) story(t testing.TB) Model {
	t.Helper()
	m := blankModel("story")
	for _, id := range []string{"speed", "resp", "intent", "urgency", "trust", "warmth"} {
		m.Nodes = append(m.Nodes, l.node(id))
	}
	for _, id := range []string{"speed-resp", "resp-intent"} {
		from, to, _ := strings.Cut(id, "-")
		m.Edges = append(m.Edges, Edge{ID: id, From: from, To: to}.filled())
	}
	for _, id := range []string{"urgency", "trust"} {
		m = l.apply(t, m, "add_moderation", object{"node": id, "edge": "speed-resp"})[0]
	}
	return m
}

func (l *lab) apply(t testing.TB, m Model, kind string, members object) []Model {
	t.Helper()
	out, _, err := Apply(at(m), op(t, kind, members))
	if err != nil {
		t.Fatal(kind, err)
	}
	return out
}

func denied(t testing.TB, m Model, reason, kind string, members object) {
	t.Helper()
	_, _, err := Apply(at(m), op(t, kind, members))
	if reason == "" {
		is(t, err, refs.ErrInvalid)
	} else {
		refused(t, err, reason)
	}
}

func TestP10_R05_03_Edge(t *testing.T) {
	l := fixture(t)
	m := l.story(t)
	same := Edge{ID: "again", From: "speed", To: "resp"}
	denied(t, m, "edge_exists", "add_edge", object{"edge": same})
	denied(t, m, "", "add_edge", object{"edge": Edge{ID: "loop", From: "resp", To: "resp"}})
	denied(t, m, "", "add_edge", object{"edge": Edge{ID: "lost", From: "resp", To: "nobody"}})
	denied(t, m, "", "add_edge", object{"edge": Edge{ID: "speed", From: "resp", To: "warmth"}})
	denied(t, m, "", "add_edge", object{"edge": Edge{ID: "x", From: "resp", To: "warmth", Expected: "up"}})
	denied(t, m, "edge_missing", "remove_edge", object{"edge": "nothing"})
	denied(t, m, "edge_missing", "reverse_edge", object{"edge": "nothing"})
	denied(t, m, "", "remove_edge", object{})
	denied(t, m, "", "remove_edge", object{"edge": "speed-resp", "more": 1})
	denied(t, m, "", "paint", object{})

	// Another study has its own arrow between variables of the same name.
	first := l.base(t)
	other := refs.Study{ID: "t11", Synthetic: true}
	nodes := []Node{}
	for _, id := range []string{"speed", "resp"} {
		o, err := l.SaveConstruct(other, me, ConstructRequest{l.head(id, 0), Meaning{Name: id}})
		must(t, err)
		nodes = append(nodes, Node{ID: id, Construct: o.Ref})
	}
	second, err := l.CreateModel(other, me, ModelRequest{RequestID: l.request(), ID: "story", Nodes: nodes, Edges: []Edge{{ID: "speed-resp", From: "speed", To: "resp", Expected: "-"}}})
	must(t, err)
	mine, theirs := decode[Model](t, first), decode[Model](t, second)
	if mine.edge("speed-resp").Expected != "+" || theirs.edge("speed-resp").Expected != "-" {
		t.Fatal("the arrows are not separate")
	}
	_, err = l.CreateModel(other, me, ModelRequest{RequestID: l.request(), ID: "borrowed", Nodes: []Node{l.node("speed")}})
	is(t, err, refs.ErrStudy)
}

func TestP10_R05_04_Insert(t *testing.T) {
	l := fixture(t)
	m := l.story(t)
	insert := object{"edge": "speed-resp", "node": "warmth", "keep_direct": true}
	kept := l.apply(t, m, "insert_mediator", insert)[0]
	if kept.edge("speed-resp") == nil || kept.edge("speed-warmth") == nil || kept.edge("warmth-resp") == nil || kept.moderation("w-trust").Status != Active {
		t.Fatalf("%+v", kept)
	}
	insert["keep_direct"] = false
	gone := l.apply(t, m, "insert_mediator", insert)[0]
	if gone.edge("speed-resp") != nil || gone.moderation("w-trust").Status != Pending || *gone.moderation("w-trust").Was != "speed-resp" {
		t.Fatalf("%+v", gone)
	}
	denied(t, m, "node_is_endpoint", "insert_mediator", object{"edge": "speed-resp", "node": "resp", "keep_direct": true})
	denied(t, m, "edge_missing", "insert_mediator", object{"edge": "nothing", "node": "warmth", "keep_direct": true})
	denied(t, m, "node_missing", "insert_mediator", object{"edge": "speed-resp", "node": "nobody", "keep_direct": true})
	denied(t, m, "node_exists", "insert_mediator", object{"edge": "speed-resp", "node": l.node("warmth"), "keep_direct": true})
	denied(t, kept, "edge_exists", "insert_mediator", object{"edge": "speed-resp", "node": "warmth", "keep_direct": true})
	// Whether the direct path stays is never guessed.
	denied(t, m, "", "insert_mediator", object{"edge": "speed-resp", "node": "warmth"})

	// The variable is on two paths, and only the named one goes.
	both := l.apply(t, kept, "add_edge", object{"edge": Edge{ID: "warmth-intent", From: "warmth", To: "intent"}})[0]
	one := l.apply(t, both, "remove_mediator", object{"in_edge": "speed-warmth", "out_edge": "warmth-resp", "restore_direct": false})[0]
	if one.edge("speed-warmth") != nil || one.edge("warmth-resp") != nil || one.edge("warmth-intent") == nil || one.node("warmth") == nil {
		t.Fatalf("%+v", one)
	}
	back := l.apply(t, gone, "remove_mediator", object{"in_edge": "speed-warmth", "out_edge": "warmth-resp", "restore_direct": true})[0]
	if back.edge("speed-resp") == nil || back.moderation("w-trust").Status != Pending {
		t.Fatal("the direct path is back, and the moderator still has to be placed")
	}
	denied(t, both, "edges_do_not_meet", "remove_mediator", object{"in_edge": "speed-resp", "out_edge": "warmth-intent", "restore_direct": false})
	denied(t, both, "edge_missing", "remove_mediator", object{"in_edge": "speed-resp", "out_edge": "nothing", "restore_direct": false})
}

func TestP10_R05_05_Hit(t *testing.T) {
	l := fixture(t)
	m := l.story(t)
	at := Layout{map[string]Point{"speed": {0, 0}, "resp": {100, 0}, "intent": {0, 10}}}
	for _, x := range []struct {
		p     Point
		state string
		edges []string
	}{
		{Point{30, 1}, "edge", []string{"speed-resp"}},
		{Point{90, 0.5}, "choose", []string{"resp-intent", "speed-resp"}},
		{Point{99, 0}, "node", []string{}},
		{Point{50, 60}, "none", []string{}},
	} {
		got := Hit(m, at, x.p, 3)
		equal(t, []any{got.State, got.Edges}, []any{x.state, x.edges})
	}
	denied(t, m, "edge_missing", "add_moderation", object{"node": "warmth", "edge": "resp"})
	denied(t, m, "node_is_endpoint", "add_moderation", object{"node": "speed", "edge": "speed-resp"})
	denied(t, m, "moderation_exists", "add_moderation", object{"node": "trust", "edge": "speed-resp"})

	moved := l.apply(t, m, "retarget", object{"moderation": "w-trust", "edge": "resp-intent"})[0]
	if *moved.moderation("w-trust").Target != "resp-intent" {
		t.Fatal(moved.Moderations)
	}
	denied(t, m, "moderation_missing", "retarget", object{"moderation": "w-nobody", "edge": "resp-intent"})
	denied(t, m, "edge_missing", "retarget", object{"moderation": "w-trust", "edge": "nothing"})
	denied(t, m, "moderation_exists", "retarget", object{"moderation": "w-trust", "edge": "speed-resp"})
	touching := l.apply(t, m, "add_edge", object{"edge": Edge{ID: "trust-intent", From: "trust", To: "intent"}})[0]
	denied(t, touching, "node_is_endpoint", "retarget", object{"moderation": "w-trust", "edge": "trust-intent"})

	cut := l.apply(t, m, "remove_edge", object{"edge": "speed-resp"})[0]
	again := l.apply(t, cut, "retarget", object{"moderation": "w-trust", "edge": "resp-intent"})[0]
	if w := again.moderation("w-trust"); w.Status != Active || w.Was != nil {
		t.Fatal(w)
	}
	gone := l.apply(t, m, "remove_moderation", object{"moderation": "w-trust"})[0]
	if gone.node("trust") == nil || gone.moderation("w-trust") != nil {
		t.Fatal("the variable stays, the moderation goes")
	}
	denied(t, gone, "moderation_missing", "remove_moderation", object{"moderation": "w-trust"})
}

func TestP10_R05_06_Joint(t *testing.T) {
	l := fixture(t)
	m := l.story(t)
	terms := func(m Model) (out []string) {
		must(t, l.read(study, func(r *reader) error {
			b, err := r.book(m)
			out = find(equations(m, b), "resp").names()
			return err
		}))
		return out
	}
	if slices.Contains(terms(m), "speed:trust:urgency") {
		t.Fatal("a second moderator asked for a triple product by itself")
	}
	pair := object{"moderations": []string{"w-urgency", "w-trust"}}
	j := l.apply(t, m, "add_joint", pair)[0]
	if got := terms(j); !slices.Contains(got, "speed:trust:urgency") || !slices.Contains(got, "trust:urgency") {
		t.Fatal(got)
	}
	denied(t, j, "joint_exists", "add_joint", pair)
	denied(t, m, "moderations_not_joinable", "add_joint", object{"moderations": []string{"w-trust"}})
	denied(t, m, "moderations_not_joinable", "add_joint", object{"moderations": []string{"w-trust", "w-trust"}})
	denied(t, m, "joint_missing", "remove_joint", object{"joint": "joint"})
	if len(l.apply(t, j, "remove_joint", object{"joint": "joint"})[0].Joints) != 0 {
		t.Fatal("still joint")
	}

	moved, changes, err := Apply(at(j), op(t, "retarget", object{"moderation": "w-trust", "edge": "resp-intent"}))
	must(t, err)
	if moved[0].Joints[0].Status != Invalid || !slices.Contains(ids(changes[0], Invalid), "joint") || slices.Contains(terms(moved[0]), "trust:urgency") {
		t.Fatalf("%+v %v", moved[0].Joints, changes)
	}
	back := l.apply(t, moved[0], "retarget", object{"moderation": "w-trust", "edge": "speed-resp"})[0]
	if back.Joints[0].Status != Invalid {
		t.Fatal("a joint question came back without being asked again")
	}
	cut := l.apply(t, j, "remove_edge", object{"edge": "speed-resp"})[0]
	if cut.Joints[0].Status != Invalid || cut.moderation("w-trust").Status != Pending {
		t.Fatalf("%+v", cut)
	}
	denied(t, cut, "moderations_not_joinable", "add_joint", pair)
}

func TestP10_R05_07_Convert(t *testing.T) {
	l := fixture(t)
	m := l.story(t)
	turn := object{"moderation": "w-trust", "node": "trust", "from": "speed", "to": "resp", "keep_direct": true}
	c := l.apply(t, m, "to_mediator", turn)[0]
	if c.moderation("w-trust") != nil || c.edge("speed-trust") == nil || c.edge("trust-resp") == nil || c.edge("speed-resp") == nil || c.moderation("w-urgency").Status != Active {
		t.Fatalf("%+v", c)
	}
	denied(t, c, "moderation_not_active", "to_mediator", turn)
	turn["to"] = "intent"
	denied(t, m, "edge_missing", "to_mediator", turn)
	cut := l.apply(t, m, "remove_edge", object{"edge": "speed-resp"})[0]
	denied(t, cut, "moderation_not_active", "to_mediator", object{"moderation": "w-trust", "node": "trust", "from": "resp", "to": "intent", "keep_direct": true})
}

func TestP10_V190_Role(t *testing.T) {
	l := fixture(t)
	first := l.story(t)
	turned := l.apply(t, first, "to_mediator", object{"moderation": "w-trust", "node": "trust", "from": "speed", "to": "resp", "keep_direct": false})[0]
	equal(t, Roles(turned)["trust"], []string{Mediator})
	// The first reading stays beside the second.
	equal(t, turned.Contrasts, []Contrast{{at(first).Ref, "to_mediator"}})

	back := l.apply(t, turned, "to_moderator", object{"node": "trust", "in_edge": "speed-trust", "out_edge": "trust-resp", "target": object{"from": "speed", "to": "resp"}})[0]
	equal(t, Roles(back)["trust"], []string{Moderator})
	if back.edge("speed-resp") == nil || back.moderation("w-urgency").Status != Pending {
		t.Fatalf("%+v", back)
	}
	denied(t, turned, "edges_do_not_meet", "to_moderator", object{"node": "resp", "in_edge": "speed-trust", "out_edge": "trust-resp", "target": "resp-intent"})
	denied(t, turned, "edge_missing", "to_moderator", object{"node": "trust", "in_edge": "speed-trust", "out_edge": "trust-resp", "target": "speed-resp"})
	denied(t, turned, "node_missing", "to_moderator", object{"node": "trust", "in_edge": "speed-trust", "out_edge": "trust-resp", "target": object{"from": "speed", "to": "nobody"}})
	denied(t, turned, "edge_missing", "to_moderator", object{"node": "trust", "in_edge": "nothing", "out_edge": "trust-resp", "target": "resp-intent"})

	// A structure is taken back as another version.
	now := At{Ref: at(turned).Ref, Model: turned, Past: func(v int) (Model, error) {
		if v != 1 {
			t.Fatal(v)
		}
		return first, nil
	}}
	now.Ref.Version = 2
	old, _, err := Apply(now, op(t, "restore", object{"version": 1}))
	must(t, err)
	equal(t, []any{old[0].Edges, old[0].Moderations, old[0].Parent.Ref.Version}, []any{first.Edges, first.Moderations, 2})
	if !slices.Contains(old[0].Contrasts, turned.Contrasts[0]) {
		t.Fatal("the comparison was dropped")
	}
	_, _, err = Apply(now, op(t, "restore", object{"version": 2}))
	is(t, err, refs.ErrInvalid)

	dropped := l.apply(t, turned, "drop_contrast", object{"ref": turned.Contrasts[0].Ref})[0]
	if len(dropped.Contrasts) != 0 {
		t.Fatal(dropped.Contrasts)
	}
	denied(t, dropped, "contrast_missing", "drop_contrast", object{"ref": turned.Contrasts[0].Ref})
	reversed := l.apply(t, first, "reverse_edge", object{"edge": "resp-intent"})[0]
	if len(reversed.Contrasts) != 1 {
		t.Fatal("the first direction is lost")
	}
}

func TestP10_R05_08_Fork(t *testing.T) {
	l := fixture(t)
	m := decode[Model](t, l.base(t))
	x := object{"edge": "resp-intent", "mediators": []any{l.node("warmth"), l.node("ability")}, "keep_direct": false}
	first, again := l.apply(t, m, "fork_order", x), l.apply(t, m, "fork_order", x)
	equal(t, first, again)
	edges := [][]string{}
	for i, m := range first {
		if m.Fork == "" || m.Fork != first[0].Fork || m.ID != "story-"+m.Fork[:8]+[]string{"-p", "-a", "-b"}[i] {
			t.Fatal(m.ID, m.Fork)
		}
		mine := []string{}
		for _, e := range m.Edges {
			mine = append(mine, e.ID)
		}
		edges = append(edges, sorted(mine))
	}
	equal(t, edges, [][]string{
		{"ability-intent", "resp-ability", "resp-warmth", "speed-resp", "warmth-intent"},
		{"ability-intent", "resp-warmth", "speed-resp", "warmth-ability"},
		{"ability-warmth", "resp-ability", "speed-resp", "warmth-intent"},
	})
	x["keep_direct"] = true
	for _, k := range l.apply(t, m, "fork_order", x) {
		if k.edge("resp-intent") == nil || k.Fork == first[0].Fork {
			t.Fatal("the direct path")
		}
	}
	// Mediators that already hang on this arrow may change their order.
	hung := l.apply(t, first[0], "add_edge", object{"edge": Edge{ID: "resp-intent", From: "resp", To: "intent"}})[0]
	again = l.apply(t, hung, "fork_order", object{"edge": "resp-intent", "mediators": []string{"warmth", "ability"}, "keep_direct": false})
	if again[1].edge("warmth-ability") == nil || again[1].edge("resp-ability") != nil {
		t.Fatalf("%+v", again[1].Edges)
	}
	busy := l.apply(t, hung, "add_edge", object{"edge": Edge{ID: "speed-warmth", From: "speed", To: "warmth"}})[0]
	denied(t, busy, "mediator_on_another_path", "fork_order", object{"edge": "resp-intent", "mediators": []string{"warmth", "ability"}, "keep_direct": false})
	denied(t, m, "node_is_endpoint", "fork_order", object{"edge": "resp-intent", "mediators": []any{"intent", l.node("ability")}, "keep_direct": false})
	denied(t, m, "edge_missing", "fork_order", object{"edge": "nothing", "mediators": x["mediators"], "keep_direct": false})
	denied(t, m, "", "fork_order", object{"edge": "resp-intent", "mediators": []any{l.node("warmth")}, "keep_direct": false})
	denied(t, m, "", "fork_order", object{"edge": "resp-intent", "mediators": []any{l.node("warmth"), l.node("warmth")}, "keep_direct": false})
	denied(t, m, "node_missing", "fork_order", object{"edge": "resp-intent", "mediators": []any{"warmth", "ability"}, "keep_direct": false})
}

func TestRemainingOperations(t *testing.T) {
	l := fixture(t)
	m := l.story(t)
	control := object{"node": l.node("inside"), "outcomes": []string{"resp", "intent"}, "reason": "事前特征"}
	c := l.apply(t, m, "add_control", control)[0]
	denied(t, c, "control_exists", "add_control", object{"node": "inside", "outcomes": []string{"resp"}, "reason": "x"})
	denied(t, m, "", "add_control", object{"node": "warmth", "outcomes": []string{}, "reason": "x"})
	denied(t, m, "", "add_control", object{"node": "warmth", "outcomes": []string{"nobody"}, "reason": "x"})
	denied(t, m, "", "add_control", object{"node": "warmth", "outcomes": []string{"resp"}, "reason": " "})
	denied(t, m, "control_missing", "remove_control", object{"control": "ctl-inside"})
	one := l.apply(t, c, "remove_node", object{"node": "intent"})[0]
	equal(t, one.Controls[0].Outcomes, []string{"resp"})
	none := l.apply(t, one, "remove_node", object{"node": "resp"})[0]
	if none.Controls[0].Status != Pending || none.moderation("w-trust").Status != Pending || len(none.Edges) != 0 {
		t.Fatalf("%+v", none)
	}
	bare := l.apply(t, c, "remove_node", object{"node": "inside"})[0]
	if len(bare.Controls) != 0 || len(l.apply(t, m, "remove_node", object{"node": "trust"})[0].Moderations) != 1 {
		t.Fatal("a control or a moderation without its variable")
	}
	denied(t, m, "node_missing", "remove_node", object{"node": "nobody"})
	denied(t, m, "node_exists", "add_node", object{"node": l.node("speed")})

	f := l.apply(t, m, "set_focal", object{"outcome": "resp", "node": "speed"})[0]
	denied(t, m, "edge_missing", "set_focal", object{"outcome": "resp", "node": "warmth"})
	if x := l.apply(t, f, "remove_node", object{"node": "speed"})[0].Focal["resp"]; x != nil {
		t.Fatal("the focal variable is gone", *x)
	}
	later := l.apply(t, m, "set_time", object{"node": "trust", "time": nil})[0]
	if later.node("trust").Time != nil {
		t.Fatal(later.node("trust"))
	}
	denied(t, m, "node_missing", "set_time", object{"node": "nobody", "time": 1})

	turned := l.apply(t, m, "redefine", object{"element": "speed-resp", "fields": object{"expected": "-"}})[0]
	if turned.edge("speed-resp").Expected != "-" || len(turned.Contrasts) != 1 {
		t.Fatalf("%+v", turned)
	}
	denied(t, m, "", "redefine", object{"element": "speed-resp", "fields": object{"from": "trust"}})
	denied(t, m, "", "redefine", object{"element": "speed-resp", "fields": object{}})
	denied(t, m, "", "redefine", object{"element": "speed", "fields": object{"construct": nil}})
	denied(t, m, "element_missing", "redefine", object{"element": "nobody", "fields": object{"reason": "x"}})
	denied(t, m, "", "batch", object{"ops": []Op{}})
	denied(t, m, "", "batch", object{"ops": []Op{op(t, "fork_order", object{}), op(t, "remove_node", object{"node": "speed"})}})
	for _, bad := range []string{`{}`, `[]`, `{"kind":"remove_node","node":"a","node":"b"}`} {
		_, _, err := Apply(at(m), json.RawMessage(bad))
		is(t, err, refs.ErrInvalid)
	}
}

func TestP10_R05_12_Cycle(t *testing.T) {
	l := fixture(t)
	m := l.story(t)
	loop := l.apply(t, m, "add_edge", object{"edge": Edge{ID: "intent-speed", From: "intent", To: "speed"}})[0]
	got := Check(loop)
	if len(got.Cycles) != 1 || len(got.Cycles[0]) != 3 || got.Executable() || got.Advice == "" {
		t.Fatalf("%+v", got)
	}
	equal(t, got.Reversed, []string{"intent-speed"})
	if x := Check(m); !x.Executable() || x.Advice != "" {
		t.Fatalf("%+v", x)
	}
	must(t, l.read(study, func(r *reader) error {
		runs, _, err := r.runsFor(nil, nil)
		must(t, err)
		b, err := r.book(loop)
		must(t, err)
		all, err := r.estimated(loop, b, runs, nil)
		must(t, err)
		for _, e := range all {
			if e.Estimable.State != No || !slices.Contains(e.Estimable.Reasons, "cycle") {
				t.Errorf("%+v", e.Estimable)
			}
		}
		return nil
	}))
}
