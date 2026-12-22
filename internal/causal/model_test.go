package causal

import (
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func asStale(err error, to **refs.Stale) bool { return errors.As(err, to) }

func TestP10_Model_Create(t *testing.T) {
	l := fixture(t)
	o := l.base(t)
	if o.Ref.Version != 1 {
		t.Fatal(o.Ref)
	}
	create := func(q ModelRequest) error {
		q.RequestID, q.ID = l.request(), "other"
		_, err := l.CreateModel(study, me, q)
		return err
	}
	speed, resp := l.node("speed"), l.node("resp")
	is(t, create(ModelRequest{Nodes: []Node{speed, speed}}), refs.ErrInvalid)
	is(t, create(ModelRequest{Nodes: []Node{speed}, Edges: []Edge{{ID: "e", From: "speed", To: "resp"}}}), refs.ErrInvalid)
	wrong := resp
	wrong.Measure = speed.Measure
	refused(t, create(ModelRequest{Nodes: []Node{wrong}}), "measure_of_other_construct")
	wrong.Construct.SHA256, wrong.Measure = speed.Construct.SHA256, nil
	is(t, create(ModelRequest{Nodes: []Node{wrong}}), refs.ErrDigest)
	_, err := l.CreateModel(study, me, ModelRequest{RequestID: l.request(), ID: "story"})
	if stale := (*refs.Stale)(nil); !asStale(err, &stale) {
		t.Fatal(err)
	}
	_, err = l.CreateModel(study, bot, ModelRequest{RequestID: l.request(), ID: "theirs"})
	is(t, err, refs.ErrIdentity)
	// A repeated variable stands at two times.
	later := resp
	later.ID, later.Time = "resp2", new(5)
	must(t, create(ModelRequest{Nodes: []Node{resp, later}, Edges: []Edge{{ID: "e", From: "resp", To: "resp2"}}}))
}

func TestP10_R05_10_Layout(t *testing.T) {
	l := fixture(t)
	l.base(t)
	move := func(base, restore int, at map[string]Point) Layout {
		t.Helper()
		o, err := l.SaveLayout(study, me, LayoutRequest{l.head("story", base), at, restore})
		must(t, err)
		return decode[Layout](t, o)
	}
	first := move(0, 0, map[string]Point{"speed": {10, 30}, "resp": {90, 30}})
	move(1, 0, map[string]Point{"speed": {40, 50}})
	equal(t, move(2, 1, nil), first)
	must(t, l.read(study, func(r *reader) error {
		o, err := r.Latest("model", "story")
		if o.Ref.Version != 1 {
			t.Fatal("moving a variable changed the model")
		}
		return err
	}))
	_, err := l.SaveLayout(study, me, LayoutRequest{l.head("story", 3), map[string]Point{"nobody": {}}, 0})
	is(t, err, refs.ErrInvalid)
	_, err = l.SaveLayout(study, bot, LayoutRequest{l.head("story", 3), nil, 1})
	is(t, err, refs.ErrIdentity)
	// Everything but the layout and the records of the requests themselves.
	files := func() (out []string) {
		must(t, fs.WalkDir(os.DirFS(l.dir), ".", func(name string, d fs.DirEntry, err error) error {
			if !d.IsDir() && !strings.Contains(name, "layout") && !strings.HasPrefix(name, "intents/") {
				out = append(out, name)
			}
			return err
		}))
		return out
	}
	before := files()
	for i := range 10 {
		move(3+i, 0, map[string]Point{"speed": {float64(i), 0}})
	}
	equal(t, files(), before)
	_, err = l.SaveLayout(study, me, LayoutRequest{l.head("story", 1), nil, 0})
	if stale := (*refs.Stale)(nil); !asStale(err, &stale) {
		t.Fatal(err)
	}
}

// Any model can be settled, whoever wrote it.
func TestNormalizeAnything(t *testing.T) {
	l := fixture(t)
	draw := func(targets ...*string) Model {
		m := blankModel("story")
		for _, id := range []string{"speed", "resp", "urgency", "trust"} {
			m.Nodes = append(m.Nodes, l.node(id))
		}
		m.Edges = []Edge{Edge{ID: "speed-resp", From: "speed", To: "resp"}.filled()}
		for i, id := range []string{"urgency", "trust"} {
			m.Moderations = append(m.Moderations, Moderation{ID: "w-" + id, Moderator: id, Target: targets[i], Status: Active})
		}
		m.Joints = []Joint{{ID: "joint", Moderations: []string{"w-trust", "w-urgency"}, Status: Active}}
		return m
	}
	b := book{}
	for _, n := range draw(nil, nil).Nodes {
		b[n.ID] = entry{Node: n}
	}
	for name, c := range map[string]struct {
		target, was *string
	}{"nothing": {}, "gone": {new("gone"), new("gone")}, "a variable": {new("resp"), new("resp")}} {
		m := draw(new("speed-resp"), c.target)
		must(t, Normalize(&m))
		w := m.moderation("w-trust")
		equal(t, []any{w.Status, w.Target, w.Was, m.Joints[0].Status, m.moderation("w-urgency").Status}, []any{Pending, nil, c.was, Invalid, Active})
		equal(t, equations(m, b)[0].names(), []string{"speed", "speed:urgency", "urgency"})
		for _, e := range project(m, b, func(id string) string { return id }).Edges {
			if e.ID == "w-trust" {
				t.Errorf("%s: %+v", name, e)
			}
		}
		// A second time nothing is left to do.
		again, err := m.clone()
		must(t, err)
		must(t, Normalize(&again))
		equal(t, again, m)
	}
	m := draw(new("speed-resp"), new("speed-resp"))
	must(t, Normalize(&m))
	equal(t, []string{m.Moderations[0].Status, m.Moderations[1].Status, m.Joints[0].Status}, []string{Active, Active, Active})
	// One that waits points at nothing, and was where it says.
	m.Moderations[1].Status = Pending
	must(t, Normalize(&m))
	if w := m.Moderations[1]; w.Target != nil || w.Was == nil || *w.Was != "speed-resp" || m.Joints[0].Status != Invalid {
		t.Fatalf("%+v %+v", w, m.Joints[0])
	}
	m.Focal = nil
	must(t, Normalize(&m))
	must(t, (&setFocal{Outcome: "resp", Node: "speed"}).apply(&m))
	for name, edit := range map[string]func(*Model){
		"state":   func(m *Model) { m.Moderations[0].Status = "maybe" },
		"joint":   func(m *Model) { m.Joints[0].Status = "" },
		"control": func(m *Model) { m.Controls = []Control{{ID: "c", Node: "trust", Outcomes: []string{"resp"}}} },
	} {
		m := draw(new("speed-resp"), new("speed-resp"))
		edit(&m)
		if err := Normalize(&m); !errors.Is(err, refs.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	m = draw(new("speed-resp"), new("speed-resp"))
	m.Moderations[0].Moderator = "speed"
	refused(t, Normalize(&m), "node_is_endpoint")
}

// No operation leaves a part without its variable, and none could be stored.
func TestDanglingParts(t *testing.T) {
	for name, edit := range map[string]func(*Model){
		"moderator": func(m *Model) { m.Moderations = []Moderation{{ID: "w", Moderator: "nobody"}} },
		"control":   func(m *Model) { m.Controls = []Control{{ID: "c", Node: "nobody"}} },
		"itself":    func(m *Model) { m.Controls = []Control{{ID: "c", Node: "x", Outcomes: []string{"x"}}} },
	} {
		m := Model{Nodes: []Node{{ID: "x"}}}
		must(t, m.check())
		edit(&m)
		if err := m.check(); !errors.Is(err, refs.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// What some parts stand on does not depend on which of them is named first.
func TestNeedsInAnyOrder(t *testing.T) {
	m := Model{
		Nodes: []Node{{ID: "x"}, {ID: "w"}, {ID: "c"}, {ID: "y1"}, {ID: "y2"}},
		Edges: []Edge{{ID: "e1", From: "x", To: "y1"}, {ID: "e2", From: "x", To: "y2"}},
		Moderations: []Moderation{{ID: "m1", Moderator: "w", Target: new("e1"), Status: Active}, {ID: "m2", Moderator: "w", Target: new("e2"), Status: Active},
			{ID: "m3", Moderator: "c", Target: new("e1"), Status: Active}},
		Joints:   []Joint{{ID: "j", Moderations: []string{"m1", "m3"}, Status: Active}},
		Controls: []Control{{ID: "k", Node: "c", Outcomes: []string{"y1", "y2"}, Status: Active}},
	}
	first := controlEdge("k", "y1")
	equal(t, sorted(m.needs(first)), sorted([]string{first, "k", "c", "y1"}))
	want := sorted([]string{first, "k", "c", "y1", "y2"})
	equal(t, sorted(m.needs(first, "k")), want)
	equal(t, sorted(m.needs("k", first)), want)
	all := m.ids()
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 5))
		r.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
		some := slices.Clone(all[:1+r.IntN(5)])
		want := m.needs(some...)
		alone := []string{}
		for _, id := range some {
			alone = append(alone, m.needs(id)...)
		}
		equal(t, want, unordered(alone))
		r.Shuffle(len(some), func(i, j int) { some[i], some[j] = some[j], some[i] })
		equal(t, m.needs(some...), want)
	}
}
