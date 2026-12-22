package layout

import (
	"errors"
	"math"
	"math/big"
	"os"
	"reflect"
	"slices"
	"testing"
)

func save(t *testing.T, s *Store, id, name string, base int, list ...Layout) Preset {
	t.Helper()
	p, err := s.SavePreset(SavePreset{id, jia, name, base, list})
	must(t, err)
	return p
}

// R01.48
func TestPresetsByName(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	a := arranged(screens(t, "single"), "float")
	lab := use(t, s, write("r1", jia, 0, a)).Layout
	save(t, s, "p1", "实验室", 0, *lab)
	a.Discussion.Container, a.Discussion.Bottom.Height = "bottom", 320
	meeting := use(t, s, write("r2", jia, 1, a)).Layout
	save(t, s, "p2", "组会", 0, *meeting)
	// Names that a file system could confuse stay separate.
	save(t, s, "p3", "lab", 0, *lab)
	save(t, s, "p4", "Lab", 0, *meeting)

	list, err := s.Presets(jia)
	must(t, err)
	want := []Preset{{"实验室", 1, []Layout{*lab}}, {"组会", 1, []Layout{*meeting}}, {"lab", 1, []Layout{*lab}}, {"Lab", 1, []Layout{*meeting}}}
	if !reflect.DeepEqual(list, want) {
		t.Fatalf("presets %+v", list)
	}
	for i, x := range []struct{ name, container string }{{"实验室", "float"}, {"组会", "bottom"}} {
		before := disk(t, s.Workspace)
		r, err := s.Resolve(x.name, ResolvePreset{jia, a.Env, a.Displays})
		must(t, err)
		unchanged(t, s.Workspace, before)
		if r.Discussion.Container != x.container || r.Source != "preset:"+x.name {
			t.Fatalf("resolved %+v", r)
		}
		w := Write{"use-" + x.container, jia, 2 + i, r.Source, r.Arrangement}
		u := use(t, s, w)
		if !reflect.DeepEqual(use(t, s, w), u) {
			t.Fatal("retry of a preset")
		}
		log := events(t, s, jia)
		n := len(log)
		if n != 4+2*i || log[n-2].Type != "preset_applied" || string(log[n-2].Data) != `{"name":"`+x.name+`"}` || log[n-1].Type != "applied" || log[n-1].Seq != int64(n) {
			t.Fatalf("events %+v", log)
		}
	}
}

func TestPresetVersions(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	one := use(t, s, write("r1", jia, 0, arranged(screens(t, "single"), "float"))).Layout
	two := use(t, s, write("r2", jia, 0, arranged(screens(t, "dual"), "window"))).Layout
	first := save(t, s, "p1", "lab", 0, *one)
	if save(t, s, "p2", "lab", 1, *one, *two).Version != 2 {
		t.Fatal("version")
	}
	if again := save(t, s, "p1", "lab", 0, *one); !reflect.DeepEqual(again, first) {
		t.Fatal("retry", again)
	}
	for _, w := range []SavePreset{{"p3", jia, "lab", 1, []Layout{*one}}, {"p1", jia, "lab", 2, []Layout{*two}}, {"p1", jia, "other", 0, []Layout{*one}}} {
		_, err := s.SavePreset(w)
		if got := collision(t, err).(Preset); w.Name == "lab" && (got.Version != 2 || len(got.Layouts) != 2) {
			t.Fatalf("latest %+v", got)
		}
	}
	for _, w := range []SavePreset{{"p4", jia, "lab", 2, nil}, {"p4", jia, "lab", 2, []Layout{*one, *one}}, {"p4", jia, " lab", 2, []Layout{*one}}, {"p4", jia, "", 0, []Layout{*one}}} {
		_, err := s.SavePreset(w)
		refused(t, err)
	}
	_, err := s.Resolve("none", ResolvePreset{jia, one.Env, one.Displays})
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unknown preset", err)
	}
	_, err = s.Resolve("lab", ResolvePreset{jia, two.Env, one.Displays})
	refused(t, err)
}

func display(w, h, x int) Display {
	return Display{Size: [2]int{w, h}, WorkArea: [4]int{x, 25, w, h - 25}, Scale: 1, Origin: [2]int{x, 0}}
}

// Each layout is told apart by the width of its right column.
func TestPresetChoice(t *testing.T) {
	t.Parallel()
	mark := func(width int, displays ...Display) Layout {
		a := arranged(displays, "right")
		a.Main.Box, a.Discussion.Window.Box = Box{0, 25, 900, 600}, Box{0, 25, 500, 500}
		a.Discussion.Right.Width = width
		return Layout{Schema, jia, a, "used", now(), "r", 0}
	}
	small, middle, large := mark(1, display(1000, 800, 0)), mark(2, display(1400, 900, 0)), mark(3, display(2000, 1200, 0))
	pair := mark(4, display(1400, 900, 0), display(1400, 900, 1400))
	dense := display(1400, 900, 0)
	dense.Scale = 2
	sharp := mark(6, dense)
	three := mark(5, display(1400, 900, 0), display(1400, 900, 1400), display(1400, 900, 2800))
	for _, x := range []struct {
		name    string
		list    []Layout
		screens []Display
		recent  map[string]int64
		want    int
	}{
		{"same screens", []Layout{small, middle, pair}, middle.Displays, map[string]int64{small.Env: 9}, 2},
		{"same sizes at another scale", []Layout{sharp, middle}, middle.Displays, map[string]int64{sharp.Env: 9}, 2},
		{"closest size", []Layout{small, large, pair}, []Display{display(1100, 900, 0)}, nil, 1},
		{"closest size, wider", []Layout{small, large}, []Display{display(1900, 1000, 0)}, nil, 3},
		{"count before size", []Layout{pair, small}, []Display{display(1400, 1000, 0)}, nil, 1},
		{"tie goes to the last used", []Layout{small, large}, []Display{display(1500, 1000, 0)}, map[string]int64{small.Env: 1, large.Env: 2}, 3},
		{"tie the other way", []Layout{small, large}, []Display{display(1500, 1000, 0)}, map[string]int64{small.Env: 2, large.Env: 1}, 1},
		{"closest count", []Layout{three, pair}, []Display{display(1000, 800, 0)}, nil, 4},
		{"count tie", []Layout{small, three}, pair.Displays, map[string]int64{three.Env: 3, small.Env: 2}, 5},
	} {
		if got := choose(x.list, x.screens, x.recent).Discussion.Right.Width; got != x.want {
			t.Errorf("%s: %d, want %d", x.name, got, x.want)
		}
	}
}

func TestPresetTieUsesHistory(t *testing.T) {
	t.Parallel()
	for _, last := range []int{0, 1} {
		s := fresh(t)
		options := []Arrangement{arranged([]Display{display(1000, 800, 0)}, "float"), arranged([]Display{display(2000, 1200, 0)}, "bottom")}
		var list []Layout
		for _, a := range options {
			list = append(list, *use(t, s, write("r"+a.Env, jia, 0, a)).Layout)
		}
		save(t, s, "p", "lab", 0, list...)
		use(t, s, write("again", jia, 1, options[last]))
		// A third layout on the screens of the other one is newer still.
		third := options[1-last]
		third.Discussion.Right.Width++
		use(t, s, write("third", jia, 1, third))
		now := []Display{display(1500, 1000, 0)}
		r, err := s.Resolve("lab", ResolvePreset{jia, Env(now), now})
		must(t, err)
		if r.Discussion.Container != options[last].Discussion.Container {
			t.Fatal("not the last used one", last, r.Discussion.Container)
		}
	}
}

// Sizes are bounded where they come in, so that no product can wrap around.
func TestWindowBounds(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	single, dual := screens(t, "single"), screens(t, "dual")
	const top = maxCoord
	for name, x := range map[string]struct {
		box Box
		ok  bool
	}{
		"the example":  {Box{0, 25, 1 << 30, 1 << 30}, false},
		"largest int":  {Box{0, 0, math.MaxInt, math.MaxInt}, false},
		"sum wraps":    {Box{math.MaxInt - 5, 0, 10, 10}, false},
		"far left":     {Box{math.MinInt, 0, 10, 10}, false},
		"far up":       {Box{0, -top - 1, 10, 10}, false},
		"at the limit": {Box{-top, -top, top, top}, true},
		"one more":     {Box{0, 0, top + 1, 10}, false},
		"too wide":     {Box{-5, 0, top + 1, 10}, false},
		"edge outside": {Box{1, 0, 10, top}, true},
		"over an edge": {Box{0, 1, 10, top}, false},
	} {
		for i, place := range []func(*Arrangement){
			func(a *Arrangement) { a.Main.Box = x.box },
			func(a *Arrangement) { a.Discussion.Window.Box = x.box },
			func(a *Arrangement) { a.Discussion.Float = x.box },
			func(a *Arrangement) {
				a.Discussion.Right.Width, a.Discussion.Bottom.Height = x.box.X+x.box.W, x.box.Y+x.box.H
			},
		} {
			a := arranged(single, "window")
			if place(&a); i == 3 && x.box.X < 0 {
				continue
			}
			if ok := a.valid(); ok != x.ok {
				t.Errorf("%s %d: valid is %v", name, i, ok)
			}
			if !a.valid() {
				_, err := s.Use(write("r", jia, 0, a))
				refused(t, err)
				continue
			}
			for _, now := range [][]Display{single, dual} {
				if got := a.fit(now); !got.valid() || !visible(got.Main.Box, now) || !visible(got.Discussion.Window.Box, now) {
					t.Errorf("%s %d: fitted to %+v", name, i, got)
				}
			}
		}
	}
	// The most extreme change of scale between valid screens.
	tiny, huge := []Display{display(1, 26, 0)}, []Display{display(top, top, 0)}
	for _, pair := range [][2][]Display{{tiny, huge}, {huge, tiny}} {
		a := arranged(pair[0], "float")
		a.Main.Box, a.Discussion.Window.Box, a.Discussion.Float = Box{-top, -top, top, top}, Box{top - 1, top - 1, 1, 1}, Box{-top, 0, 2, top}
		a.Discussion.Right.Width, a.Discussion.Bottom.Height = top, top
		if got := a.fit(pair[1]); !a.valid() || !got.valid() || !visible(got.Main.Box, pair[1]) || !visible(got.Discussion.Window.Box, pair[1]) {
			t.Errorf("extreme scale: %+v", got)
		}
	}
	for name, d := range map[string]Display{"size": display(top+1, 800, 0), "work area": {[2]int{100, 100}, [4]int{0, 0, 1 << 40, 100}, 1, false, [2]int{}}, "size alone": {[2]int{1 << 40, 100}, [4]int{0, 0, 100, 100}, 1, false, [2]int{}}} {
		if validDisplays([]Display{d}) {
			t.Error("accepted a screen with a huge", name)
		}
	}
	if far := []Display{display(1000, 800, 0), display(1000, 800, 1<<62)}; validDisplays(far) {
		t.Error("accepted a screen far away")
	}
	// Around the limit of 80%, compared with exact arithmetic.
	for _, w := range []int{1, 5, 10, 999, 1000, 1512, 3000, top} {
		for _, h := range []int{1, 5, 957, 1200, top} {
			for _, x := range []int{-w, -w/5 - 1, -w / 5, -w/5 + 1, 0, 1512 - 4*w/5, 1512 - 4*w/5 + 1} {
				for _, y := range []int{25 - h/5 - 1, 25 - h/5, 25, 982 - 4*h/5} {
					if b := (Box{x, y, w, h}); b.within() && b.reachable(single) != visible(b, single) {
						t.Errorf("%+v: %v", b, b.reachable(single))
					}
				}
			}
		}
	}
}

// visible is the 80% rule in numbers of any size.
func visible(b Box, screens []Display) bool {
	n := func(v int) *big.Int { return big.NewInt(int64(v)) }
	overlap := func(at, size, from, length int) *big.Int {
		end, stop := new(big.Int).Add(n(at), n(size)), new(big.Int).Add(n(from), n(length))
		if end.Cmp(stop) > 0 {
			end = stop
		}
		start := n(max(at, from))
		if end.Cmp(start) < 0 {
			return n(0)
		}
		return end.Sub(end, start)
	}
	whole := new(big.Rat).SetInt(new(big.Int).Mul(n(b.W), n(b.H)))
	return slices.ContainsFunc(screens, func(d Display) bool {
		w, h := overlap(b.X, b.W, d.WorkArea[0], d.WorkArea[2]), overlap(b.Y, b.H, d.WorkArea[1], d.WorkArea[3])
		part := new(big.Rat).SetInt(w.Mul(w, h))
		return part.Quo(part, whole).Cmp(big.NewRat(4, 5)) >= 0
	})
}

// R01.51: every window stays within reach after the screens changed.
func TestPresetFits(t *testing.T) {
	t.Parallel()
	dual, single := screens(t, "dual"), screens(t, "single")
	lab := arranged(dual, "window")
	lab.Discussion.Window = Window{1, Box{1580, 40, 640, 900}}

	if got := lab.fit(dual); !reflect.DeepEqual(got, lab) {
		t.Fatalf("the same screens moved something: %+v", got)
	}
	got := lab.fit(single)
	if got.Discussion.Window.Display != 0 || got.Main != lab.Main || got.Env != Env(single) || !got.valid() {
		t.Fatalf("lost screen: %+v", got)
	}
	// Half of the size in both directions, below a menu bar.
	half := []Display{{Size: [2]int{756, 491}, WorkArea: [4]int{0, 25, 756, 466}, Scale: 1, Origin: [2]int{}}}
	got = arranged(single, "float").fit(half)
	want := Discussion{"float", Box{336, 75, 420, 360}, Right{190}, Bottom{140}, Window{0, Box{405, 28, 320, 450}}}
	want.Float = Box{470, 75, 210, 180}
	if got.Discussion != want || got.Main.Box != (Box{0, 25, 756, 466}) {
		t.Fatalf("scaled %+v", got)
	}
	// On the same screens the researcher's own places stay, also partly off
	// the screen or on another one than the layout names.
	for x, stays := range map[int]bool{-64: true, -128: true, -135: false, 1512 + 10: true} {
		a := arranged(dual, "window")
		a.Discussion.Window = Window{0, Box{x, 55, 640, 900}}
		if got = a.fit(dual); (got.Discussion.Window == a.Discussion.Window) != stays || !got.Discussion.Window.reachable(dual) {
			t.Fatalf("at %d: %+v", x, got.Discussion.Window)
		}
	}
	// The Dock grew over the discussion window on the same screens.
	dock := screens(t, "single")
	dock[0].WorkArea = [4]int{0, 25, 1000, 957}
	a := arranged(single, "window")
	if got = a.fit(dock); got.Env != a.Env || got.Discussion.Window == a.Discussion.Window {
		t.Fatal("window left behind the Dock")
	}
	left := []Display{{Size: [2]int{1920, 1080}, WorkArea: [4]int{-1920, 0, 1920, 1080}, Scale: 1, Origin: [2]int{-1920, 0}}, single[0]}
	big := arranged(dual, "window")
	big.Main.Window, big.Discussion.Window = Window{1, Box{4000, 1400, 2560, 1440}}, Window{0, Box{-600, 900, 640, 900}}
	for _, a := range []Arrangement{lab, arranged(single, "float"), big} {
		for _, now := range [][]Display{single, half, dual, left, dock} {
			got := a.fit(now)
			for _, w := range []Window{got.Main.Window, got.Discussion.Window} {
				d := now[w.Display].WorkArea
				in := max(0, min(w.X+w.W, d[0]+d[2])-max(w.X, d[0])) * max(0, min(w.Y+w.H, d[1]+d[3])-max(w.Y, d[1]))
				if 100*in < 80*w.W*w.H || !got.valid() {
					t.Fatalf("%d of %d points visible: %+v", in, w.W*w.H, got)
				}
			}
			f, m := got.Discussion.Float, got.Main
			if a.Env != got.Env && (f.X < m.X || f.Y < m.Y || f.X+f.W > m.X+m.W || f.Y+f.H > m.Y+m.H) {
				t.Fatalf("the panel %+v is outside the main window %+v", f, m)
			}
		}
	}
	// The third screen is gone and the primary one is not the first.
	wall := arranged([]Display{display(1000, 800, 0), display(1000, 800, 1000), display(1000, 800, 2000)}, "window")
	wall.Main.Box, wall.Discussion.Window = Box{0, 25, 900, 600}, Window{2, Box{2100, 100, 500, 500}}
	if got = wall.fit(left); got.Discussion.Window.Display != 1 {
		t.Fatalf("a window of a lost screen went to %d", got.Discussion.Window.Display)
	}
}
