package session

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

func testPlace(branch string) Place {
	ctx := lineage.Context{Study: "t01", Branch: branch, Run: "run1", Map: "tree", Object: lineage.Object{Kind: "record", ID: "r1"}, Sample: []string{}}
	return Place{branch, ctx.Run, strings.Repeat("1", 64), ctx.Map, Object{"record", "r1", "1"}, ctx}
}
func position(branch string, n int) *Position {
	return &Position{Place: testPlace(branch), Viewport: Viewport{Map: "tree", Zoom: 1}, Breakpoint: new("bp"), Version: n, Filters: map[string]json.RawMessage{"kept": json.RawMessage("true")}}
}
func event(id, kind string) Event { return Event{Actor: "researcher", Type: kind, RequestID: id} }
func mark(id string, base int64) Event {
	e := event(id, "mark_set")
	e.MarkID = id
	e.MarkBase = &base
	e.Pos = position("base", 1)
	e.Condition = &Condition{Kind: "until_start"}
	return e
}
func edit(id, branch string, n int) Write {
	p := position(branch, n)
	e := event(id, "edit")
	e.Surface = "note"
	e.Pos = p
	return Write{BPID: "bp", RequestID: id, BaseVersion: n - 1, Event: &e, Breakpoint: Breakpoint{Place: p.Place, Viewport: p.Viewport, Kind: "edit", Editor: Editor{Surface: "note", Target: json.RawMessage(`"r1"`), Fields: map[string]json.RawMessage{"text": json.RawMessage(`"字"`)}, Focus: Focus{"text", 1, 1, "none"}}}}
}
func TestFoldSnapshots(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		branch, kind, id string
		want             MarkStatus
	}{
		{"base", "record", "r1", Released}, {"other", "record", "r1", Active}, {"base", "record", "r2", Active}, {"base", "coefficient", "r1", Active},
	} {
		m := mark("m", 0)
		m.Seq = 1
		e := *edit("b", tc.branch, 2).Event
		e.Seq = 2
		e.Pos.Place.Object = Object{tc.kind, tc.id, "2"}
		s := Fold([]Event{m, e})
		if s.Mark.State != tc.want {
			t.Errorf("branch=%s kind=%s id=%s got %s want %s", tc.branch, tc.kind, tc.id, s.Mark.State, tc.want)
		}
		if tc.want == Released && s.MarkVersion != 2 {
			t.Error("release seq")
		}
	}
}
func TestResolvePriority(t *testing.T) {
	t.Parallel()
	if Resolve(Fold(nil)).Rule != "home" {
		t.Fatal("home")
	}
	v := event("v", "view")
	v.Seq = 1
	v.Pos = position("base", 0)
	v.Pos.Breakpoint = nil
	for _, kind := range []string{"decide", "run_request"} {
		d := event("d", kind)
		d.Seq = 3
		d.Place = new(testPlace("base"))
		d.Ref = "ref"
		m := mark("m", 0)
		m.Seq = 2
		s := Fold([]Event{v, m, d})
		if s.LastView == nil || s.LastView.Seq != 1 || Resolve(s).Seq != 1 || s.Mark.State != Released {
			t.Errorf("%s must release but preserve last_view", kind)
		}
	}
	e := *edit("e", "base", 1).Event
	e.Seq = 2
	c := event("c", "cursor")
	c.Seq = 3
	c.Pos = position("else", 2)
	c.Pos.Viewport.Zoom = 2
	c.Pos.Filters = nil
	s := Fold([]Event{v, e, c})
	r := Resolve(s)
	if r.Seq != 2 || r.Pos.Place.Branch != "base" || r.Pos.Version != 2 || r.Pos.Viewport.Zoom != 2 || r.Pos.Filters != nil || s.LastEdit.Pos.Version != 1 {
		t.Fatal("cursor changed research target or lost viewport")
	}
	m := mark("m", 0)
	m.Seq = 2
	if Fold([]Event{m, c}).Mark.State != Active {
		t.Fatal("cursor released mark")
	}
	for _, kind := range []string{"view", "discuss_read", "discuss_draft"} {
		cl := event("class", "classes_set")
		cl.Seq = 3
		cl.Classes = Classes{kind: Research}
		x := event("x", kind)
		x.Seq = 4
		x.Pos = position("base", 2)
		rule := "last_discussion"
		if kind == "view" {
			x.Pos = v.Pos
			rule = "last_view"
		} else {
			x.Pos.Discussion = &Discussion{TaskID: "thread", End: 4}
		}
		after := event("after", "classes_set")
		after.Seq = 5
		after.Classes = Classes{kind: Browse}
		s = Fold([]Event{v, e, cl, x, after})
		r = Resolve(s)
		if r.Seq != 4 || r.Rule != rule || !reflect.DeepEqual(r.Pos, x.Pos) || s.LastDiscussion != nil {
			t.Errorf("historical class %s", kind)
		}
	}
}

func TestFoldResearcherOnly(t *testing.T) {
	t.Parallel()
	m := mark("m", 0)
	m.Seq = 2
	for _, actor := range []string{"assistant", "system"} {
		foreign := *edit("reply", "base", 2).Event
		foreign.Actor = actor
		foreign.Seq = 3
		log := []Event{foreign, m}
		s := Fold(log)
		if s.Mark.State != Active || s.LastEdit != nil || s.LastResearchTarget != nil || log[0].Seq != 3 {
			t.Fatal("non-researcher changed replay", actor)
		}
	}
}
