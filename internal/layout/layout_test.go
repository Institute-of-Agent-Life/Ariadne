package layout

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const samples = "../../examples/p09-layout/"

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func fresh(t *testing.T) *Store { return &Store{Workspace: t.TempDir()} }

var jia, real = Study{"jia", true}, Study{"jia", false}

// screens reads the sample sets, so both sides agree on the environment key.
func screens(t *testing.T, name string) []Display {
	t.Helper()
	raw, err := os.ReadFile(samples + "screens/" + name + ".json")
	must(t, err)
	var doc struct{ Displays []Display }
	must(t, json.Unmarshal(raw, &doc))
	return doc.Displays
}

func arranged(displays []Display, container string) Arrangement {
	return Arrangement{Env: Env(displays), Displays: displays,
		Discussion: Discussion{Container: container, Float: Box{940, 150, 420, 360}, Right: Right{380}, Bottom: Bottom{280},
			Window: Window{0, Box{810, 55, 640, 900}}},
		Main: MainWindow{Window: Window{0, Box{0, 25, 1512, 945}}}}
}
func write(id string, study Study, base int, a Arrangement) Write {
	return Write{id, study, base, "used", a}
}
func use(t *testing.T, s *Store, w Write) Used {
	t.Helper()
	u, err := s.Use(w)
	must(t, err)
	return u
}
func collision(t *testing.T, err error) any {
	t.Helper()
	var c *Conflict
	if !errors.As(err, &c) {
		t.Fatalf("want a conflict, got %v", err)
	}
	return c.Latest
}
func refused(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("want a refusal, got %v", err)
	}
}
func events(t *testing.T, s *Store, study Study) []Event {
	t.Helper()
	list, err := s.Events(study, 0)
	must(t, err)
	return list
}

// disk describes every file and folder, to show that an operation wrote
// nothing.
func disk(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	must(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || strings.HasPrefix(d.Name(), "._") {
			return err
		}
		info, err := d.Info()
		must(t, err)
		var raw []byte
		if !d.IsDir() {
			raw, err = os.ReadFile(p)
		}
		files[strings.TrimPrefix(p, dir)] = fmt.Sprint(info.Mode(), info.Size(), info.ModTime().UnixNano(), " ", string(raw))
		return err
	}))
	return files
}
func unchanged(t *testing.T, dir string, before map[string]string) {
	t.Helper()
	if after := disk(t, dir); !maps.Equal(before, after) {
		t.Fatalf("files changed: %v", after)
	}
}

func TestEnvironment(t *testing.T) {
	t.Parallel()
	one, two := screens(t, "single"), screens(t, "dual")
	// Computed from the samples by the description of the format alone.
	if Env(one) != "a1cf85abb22dab74" || Env(two) != "94f08b3107308cd0" {
		t.Fatal("environment key", Env(one), Env(two))
	}
	moved := screens(t, "single")
	moved[0].WorkArea = [4]int{0, 25, 1512, 880}
	if Env(moved) != Env(one) || Env([]Display{two[1], two[0]}) != Env(two) {
		t.Fatal("the Dock or the listing order changed the environment")
	}
	if EnvName(one) != "单屏 1512×982" || EnvName(two) != "双屏 1512×982 + 2560×1440" {
		t.Fatal("name", EnvName(one), EnvName(two))
	}
}

func TestStoredFormat(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	u := use(t, s, write("r1", jia, 0, arranged(screens(t, "single"), "float")))
	dir := filepath.Join(s.Workspace, "layouts/jia@synthetic")
	raw, err := os.ReadFile(filepath.Join(dir, "envs/a1cf85abb22dab74/v1.json"))
	must(t, err)
	var got, want any
	must(t, json.Unmarshal(raw, &got))
	must(t, json.Unmarshal([]byte(`{"schema":"ariadne.layout/v1","study":{"id":"jia","synthetic":true},"env":"a1cf85abb22dab74",
		"displays":[{"size":[1512,982],"work_area":[0,25,1512,957],"scale":2,"internal":true,"origin":[0,0]}],
		"discussion":{"container":"float","float":{"x":940,"y":150,"w":420,"h":360},"right":{"width":380},"bottom":{"height":280},
			"window":{"display":0,"x":810,"y":55,"w":640,"h":900}},
		"main":{"display":0,"x":0,"y":25,"w":1512,"h":945,"maximized":false},
		"focus_mode":false,"source":"used","request_id":"r1","base_version":0,"at":"`+u.Layout.At+`"}`), &want))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stored %s", raw)
	}
	log := events(t, s, jia)
	if len(log) != 1 || log[0].Type != "applied" || log[0].Actor != "researcher" || log[0].At != u.Layout.At || log[0].RequestID != "r1" ||
		string(log[0].Data) != `{"version":1,"source":"used"}` {
		t.Fatalf("event %+v", log)
	}
}

// R01.46 and R01.47
func TestLayoutsStayApart(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	one, two := arranged(screens(t, "single"), "float"), arranged(screens(t, "dual"), "window")
	two.Discussion.Window = Window{1, Box{1580, 40, 640, 900}}
	yi := Study{"yi", true}
	use(t, s, write("a", jia, 0, one))
	use(t, s, write("b", jia, 0, two))
	use(t, s, write("c", yi, 0, arranged(screens(t, "single"), "bottom")))
	for _, x := range []struct {
		study     Study
		screens   string
		container string
		others    int
	}{{jia, "single", "float", 1}, {jia, "dual", "window", 1}, {yi, "single", "bottom", 0}} {
		o, err := s.Open(x.study, Env(screens(t, x.screens)), nil)
		must(t, err)
		if o.State != "used" || o.Version != 1 || o.Layout.Discussion.Container != x.container || len(o.Others) != x.others {
			t.Fatalf("%v %s: %+v", x.study, x.screens, o)
		}
	}
	o, err := s.Open(jia, Env(screens(t, "single")), nil)
	must(t, err)
	if o.Others[0].Env != two.Env || !reflect.DeepEqual(o.Others[0].Displays, two.Displays) || o.Others[0].Version != 1 {
		t.Fatal("other environment", o.Others)
	}
}

func TestSameIDOtherIdentity(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	a := arranged(screens(t, "single"), "float")
	l := use(t, s, write("a", jia, 0, a)).Layout
	_, err := s.SavePreset(SavePreset{"p", jia, "lab", 0, []Layout{*l}})
	must(t, err)
	_, err = s.Set(SetSettings{RequestID: "s", Target: "study", Study: &jia, Set: Settings{Preview: "immediate"}})
	must(t, err)
	_, err = s.Suggest(suggestion("s1", jia))
	must(t, err)

	o, err := s.Open(real, a.Env, sites{})
	must(t, err)
	presets, err := s.Presets(real)
	must(t, err)
	set, err := s.Settings(real)
	must(t, err)
	fed, err := s.Feedback(real)
	must(t, err)
	if o.State != "first_open" || len(presets)+len(fed.Entries)+len(events(t, s, real)) != 0 || set.Settings.Preview != "icon" {
		t.Fatal("the real study sees the synthetic one")
	}
	if _, err = os.Lstat(filepath.Join(s.Workspace, "layouts/jia@real")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("reading created a folder")
	}
	// The same request id is free in the other study.
	if use(t, s, write("a", real, 0, a)).Version != 1 {
		t.Fatal("request ids are shared")
	}
	for _, q := range [][2]string{{"jia", ""}, {"jia", "1"}, {"", "true"}, {"../x", "true"}} {
		_, err = NamedStudy(q[0], q[1])
		refused(t, err)
	}
	if got, err := NamedStudy("jia", "false"); err != nil || got != real {
		t.Fatal("identity", got, err)
	}
	// Many disks do not tell upper from lower case.
	_, err = s.Use(write("a", Study{"JIA", true}, 0, a))
	refused(t, err)
	// A layout of one study cannot be saved under the other.
	_, err = s.SavePreset(SavePreset{"p", real, "lab", 0, []Layout{*l}})
	refused(t, err)
}

func TestVersions(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	a := arranged(screens(t, "single"), "right")
	first := use(t, s, write("r1", jia, 0, a))
	b := a
	b.Discussion.Right.Width = 500
	second := use(t, s, write("r2", jia, 1, b))
	if second.Version != 2 {
		t.Fatal("version", second.Version)
	}
	before := disk(t, s.Workspace)

	for _, base := range []int{0, 2} { // A retry may carry a newer base.
		if again := use(t, s, write("r1", jia, base, a)); !reflect.DeepEqual(again, first) {
			t.Fatalf("retry %+v", again)
		}
	}
	other := arranged(screens(t, "dual"), "right")
	for name, w := range map[string]Write{
		"stale base": write("r3", jia, 1, a), "future base": write("r3", jia, 3, a),
		"same id, other content": write("r1", jia, 2, b), "same id, other screens": write("r1", jia, 0, other),
	} {
		_, err := s.Use(w)
		got := collision(t, err).(Used)
		if want := map[bool]int{true: 0, false: 2}[w.Env == other.Env]; got.Version != want {
			t.Fatal(name, got.Version)
		}
	}
	unchanged(t, s.Workspace, before)
	if log := events(t, s, jia); len(log) != 2 || log[1].Seq != 2 {
		t.Fatal("events", log)
	}
}

// R01.52: a layout never carries the work itself.
func TestRefusesWork(t *testing.T) {
	t.Parallel()
	good, err := json.Marshal(write("r1", jia, 0, arranged(screens(t, "single"), "float")))
	must(t, err)
	if _, err = Parse[Write](good); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"draft", "caret", "selection", "canvas", "messages", "task_id"} {
		for _, at := range []string{`{"request_id"`, `{"container"`, `{"display"`} {
			body := strings.Replace(string(good), at, `{"`+field+`":"x",`+at[1:], 1)
			if body == string(good) {
				t.Fatal("no change for", at)
			}
			_, err = Parse[Write]([]byte(body))
			refused(t, err)
		}
	}
	for _, missing := range []string{`"synthetic":true`, `"focus_mode":false`, `"maximized":false`, `"base_version":0`} {
		body := strings.NewReplacer(`,`+missing, "", missing+`,`, "").Replace(string(good))
		if body == string(good) {
			t.Fatal("no change for", missing)
		}
		_, err = Parse[Write]([]byte(body))
		refused(t, err)
	}
	twice := strings.Replace(string(good), `{"request_id"`, `{"base_version":0,"request_id"`, 1)
	_, err = Parse[Write]([]byte(twice))
	refused(t, err)
	report := func(data string) error {
		_, err := fresh(t).Report(Report{"r", jia, "fit", "a1cf85abb22dab74", json.RawMessage(data)})
		return err
	}
	must(t, report(`{"container":"float","activity":"type"}`))
	refused(t, report(`{"container":"float","activity":"type","draft":"x"}`))
}

func TestRefusesBadLayouts(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	good := func() Write { return write("r1", jia, 0, arranged(screens(t, "dual"), "float")) }
	for name, spoil := range map[string]func(*Write){
		"first fit":        func(w *Write) { w.Source = "first_fit" },
		"unknown source":   func(w *Write) { w.Source = "other" },
		"unknown preset":   func(w *Write) { w.Source = "preset:none" },
		"container":        func(w *Write) { w.Discussion.Container = "tab" },
		"env":              func(w *Write) { w.Env = "a1cf85abb22dab74" },
		"no such screen":   func(w *Write) { w.Main.Display = 2 },
		"negative screen":  func(w *Write) { w.Discussion.Window.Display = -1 },
		"empty window":     func(w *Write) { w.Main.W = 0 },
		"missing size":     func(w *Write) { w.Discussion.Right.Width = 0 },
		"screen order":     func(w *Write) { w.Displays[0], w.Displays[1] = w.Displays[1], w.Displays[0] },
		"no primary":       func(w *Write) { w.Displays = w.Displays[1:]; w.Env = Env(w.Displays) },
		"study":            func(w *Write) { w.Study.ID = "../jia" },
		"request id":       func(w *Write) { w.RequestID = "" },
		"negative version": func(w *Write) { w.BaseVersion = -1 },
	} {
		w := good()
		spoil(&w)
		if _, err := s.Use(w); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name := range disk(t, s.Workspace) { // Only the lock of the study may exist.
		if !strings.HasPrefix("/layouts/jia@synthetic/.lock", name) {
			t.Fatal("a refused layout left", name)
		}
	}
}

func TestOpeningState(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	env := Env(screens(t, "single"))
	b := bench(t, "jia")
	state := func() string {
		t.Helper()
		o, err := s.Open(jia, env, sites{jia: b})
		must(t, err)
		return o.State
	}
	if state() != "first_open" {
		t.Fatal("empty study")
	}
	b.event("open", "open_study")
	b.event("leave", "leave")
	if state() != "first_open" {
		t.Fatal("opening is not work")
	}
	b.view("v", "a", Moment{})
	if state() != "scene_only" {
		t.Fatal("a view is work")
	}
	// A layout for other screens is enough without any work.
	use(t, s, write("r", Study{"yi", true}, 0, arranged(screens(t, "dual"), "float")))
	o, err := s.Open(Study{"yi", true}, env, sites{})
	must(t, err)
	if o.State != "scene_only" || o.Version != 0 || o.Layout != nil || len(o.Others) != 1 {
		t.Fatalf("other screens %+v", o)
	}
	use(t, s, write("r", jia, 0, arranged(screens(t, "single"), "float")))
	if state() != "used" {
		t.Fatal("used")
	}
	broken := errors.New("session unreadable")
	if _, err = s.Open(real, env, sites{real: {fail: broken}}); !errors.Is(err, broken) {
		t.Fatal("an unreadable session looks like a first visit", err)
	}
}

func TestReports(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	one := arranged(screens(t, "single"), "float")
	list := []Report{
		{"e1", jia, "env_changed", one.Env, json.RawMessage(`{"old":"94f08b3107308cd0","new":"a1cf85abb22dab74","displays":[{"size":[1512,982],"work_area":[0,25,1512,957],"scale":2,"internal":true,"origin":[0,0]}]}`)},
		{"e2", jia, "fit", one.Env, json.RawMessage(`{"container":"float","activity":"read"}`)},
		{"e3", jia, "window", one.Env, json.RawMessage(`{"windows":[{"role":"main","display":0,"bounds":[0,25,1512,945],"container":"float","geometry":"simulated"}]}`)},
		{"e4", jia, "handoff", one.Env, json.RawMessage(`{"state":"done","epoch":2,"version":5}`)},
	}
	raw, err := json.Marshal(rejected{1, "used", one})
	must(t, err)
	list = append(list, Report{"e5", jia, "rejected_write", one.Env, raw})
	for i, r := range list {
		e, err := s.Report(r)
		must(t, err)
		if e.Seq != int64(i)+1 || e.Actor != "system" {
			t.Fatalf("%+v", e)
		}
		// The order of the keys means nothing.
		var fields map[string]any
		must(t, json.Unmarshal(r.Data, &fields))
		sorted, _ := json.Marshal(fields)
		if bytes.Equal(sorted, r.Data) {
			t.Fatal("the keys are in order already", r.Type)
		}
		for _, data := range [][]byte{r.Data, sorted} {
			r.Data = data
			if again, err := s.Report(r); err != nil || !reflect.DeepEqual(e, again) {
				t.Fatal("retry", again, err)
			}
		}
	}
	for i, x := range map[int][2]string{1: {"read", "type"}, 2: {"945", "944"}, 4: {`"base_version":1`, `"base_version":2`}} {
		changed := list[i]
		changed.Data = bytes.Replace(changed.Data, []byte(x[0]), []byte(x[1]), 1)
		_, err = s.Report(changed)
		if old := collision(t, err).(Event); old.Seq != int64(i)+1 {
			t.Fatal("conflict", old)
		}
	}
	// The core alone states that a layout, a preset or an answer was recorded.
	for kind, data := range map[string]string{"applied": `{"version":1,"source":"used"}`, "preset_applied": `{"name":"lab"}`,
		"suggested": `{"suggestion_id":"s","container":"float"}`, "feedback": `{"suggestion_id":"s","response":"closed"}`, "note": `{}`,
		"env_changed": `{"old":"","new":"94f08b3107308cd0","displays":[]}`, "handoff": `{"state":"half","epoch":1,"version":1}`} {
		_, err = s.Report(Report{"x", jia, kind, one.Env, json.RawMessage(data)})
		refused(t, err)
	}
	_, err = s.Report(Report{"x", jia, "fit", "", list[1].Data})
	refused(t, err)
	for old, bad := range map[string]string{"1512,945": "1512,1099511627776", "[0,25,": "[-9223372036854775808,25,", `"display":0`: `"display":16`} {
		data := strings.Replace(string(list[2].Data), old, bad, 1)
		if data == string(list[2].Data) {
			t.Fatal("nothing to change", old)
		}
		_, err = s.Report(Report{"x", jia, "window", one.Env, json.RawMessage(data)})
		refused(t, err)
	}
	rest, err := s.Events(jia, 3)
	must(t, err)
	if len(rest) != 2 || rest[0].Seq != 4 {
		t.Fatal("after", rest)
	}
	// Moving windows never stores a layout.
	if o, err := s.Open(jia, one.Env, sites{}); err != nil || o.State != "first_open" {
		t.Fatal("a report became a layout", o, err)
	}
}
