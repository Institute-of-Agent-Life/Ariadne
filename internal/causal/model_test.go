package causal

import (
	"errors"
	"io/fs"
	"os"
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
