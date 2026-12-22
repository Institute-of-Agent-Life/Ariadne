package layout

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
)

// operation is one write that a child process carries out.
type operation struct {
	Write   *Write
	Preset  *SavePreset
	Suggest *Suggestion
	Answer  *Answer
	Set     *SetSettings
	Report  *Report
}

func (o operation) run(s *Store) (any, error) {
	switch {
	case o.Write != nil:
		return s.Use(*o.Write)
	case o.Preset != nil:
		return s.SavePreset(*o.Preset)
	case o.Suggest != nil:
		return s.Suggest(*o.Suggest)
	case o.Answer != nil:
		return s.Answer(*o.Answer)
	case o.Set != nil:
		return s.Set(*o.Set)
	}
	return s.Report(*o.Report)
}

// child stops at the named phase with the lock held and waits to be killed.
func child(t *testing.T) {
	var o operation
	must(t, json.NewDecoder(os.Stdin).Decode(&o))
	seen := map[string]int{}
	s := &Store{Workspace: os.Getenv("P09_WORK"), stage: func(at string) {
		seen[at]++
		if at == "row" {
			at += strings.Repeat("+", seen["row"]-1)
		}
		if at == os.Getenv("P09_KILL") {
			must(t, json.NewEncoder(os.Stdout).Encode(at))
			io.Copy(io.Discard, os.Stdin)
			t.Fatal("parent closed the gate")
		}
	}}
	_, err := o.run(s)
	must(t, err)
	must(t, json.NewEncoder(os.Stdout).Encode("done"))
}

func killed(t *testing.T, s *Store, o operation, phase string) {
	t.Helper()
	bin, err := os.Executable()
	must(t, err)
	c := exec.Command(bin, "-test.run=^TestKilledWriter$")
	c.Env = append(os.Environ(), "P09_WORK="+s.Workspace, "P09_KILL="+phase)
	in, err := c.StdinPipe()
	must(t, err)
	out, err := c.StdoutPipe()
	must(t, err)
	must(t, c.Start())
	must(t, json.NewEncoder(in).Encode(o))
	var at string
	err = json.NewDecoder(out).Decode(&at)
	c.Process.Signal(syscall.SIGKILL)
	if wait := c.Wait(); wait == nil || c.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatal("not killed", wait)
	}
	if err != nil || at != phase {
		t.Fatalf("stopped at %q, want %q: %v", at, phase, err)
	}
}

// Every write is killed at every step. Then another writer comes first and the
// original request is sent again. The outcome must be that of one request.
func TestKilledWriter(t *testing.T) {
	if os.Getenv("P09_WORK") != "" {
		child(t)
		return
	}
	one := arranged(screens(t, "single"), "float")
	wide := one
	wide.Discussion.Container = "bottom"
	inPreset := Layout{Schema, jia, one, "used", now(), "old", 0}
	next, preset, answered, shown := write("new", jia, 1, wide), Write{"new", jia, 1, "preset:lab", wide}, answer("s1", "closed"), suggestion("s2", jia)
	change := set("new", &jia, 0, Settings{Preview: "immediate"})
	for _, x := range []struct {
		name string
		op   operation
		log  []string // The events that the request adds.
		rows int      // Rows that it appends.
		file string
	}{
		{"layout", operation{Write: &next}, []string{"applied"}, 1, "envs/" + one.Env + "/v2.json"},
		{"preset layout", operation{Write: &preset}, []string{"preset_applied", "applied"}, 2, "envs/" + one.Env + "/v2.json"},
		{"save preset", operation{Preset: &SavePreset{"new", jia, "组会", 0, []Layout{inPreset}}}, nil, 1, fsName("组会")},
		{"suggestion", operation{Suggest: &shown}, []string{"suggested"}, 2, ""},
		{"answer", operation{Answer: &answered}, []string{"feedback"}, 2, ""},
		{"settings", operation{Set: &change}, nil, 0, "settings/v1.json"},
	} {
		var phases []string
		if x.rows > 0 {
			phases = append(phases, "pending")
		}
		if x.file != "" {
			phases = append(phases, "writing", "before-rename", "published")
		}
		for i := range x.rows {
			phases = append(phases, "row"+strings.Repeat("+", i))
		}
		for _, phase := range phases {
			t.Run(x.name+"/"+phase, func(t *testing.T) {
				t.Parallel()
				s := fresh(t)
				use(t, s, write("first", jia, 0, one))
				save(t, s, "p", "lab", 0, inPreset)
				_, err := s.Suggest(suggestion("s1", jia))
				must(t, err)
				before := events(t, s, jia)
				killed(t, s, x.op, phase)

				dir := filepath.Join(s.Workspace, "layouts/jia@synthetic")
				early := x.file != "" && (phase == "pending" || phase == "writing" || phase == "before-rename")
				if _, err = os.Lstat(filepath.Join(dir, x.file)); early != errors.Is(err, os.ErrNotExist) {
					t.Fatal("killed at the wrong moment", err)
				}
				var intent pending
				if x.rows > 0 {
					raw, err := os.ReadFile(filepath.Join(dir, pendingFile))
					must(t, err)
					must(t, json.Unmarshal(raw, &intent))
				}

				// Another window writes first.
				_, err = s.Report(Report{"other", jia, "fit", one.Env, json.RawMessage(`{"container":"float","activity":"type"}`)})
				must(t, err)
				log := events(t, s, jia)
				added := log[len(before):]
				if early {
					if len(added) != 1 {
						t.Fatalf("events of an unpublished version: %+v", added)
					}
				} else {
					if len(added) != len(x.log)+1 {
						t.Fatalf("missing events: %+v", added)
					}
					for i, kind := range x.log {
						row, _ := json.Marshal(added[i])
						at := len(intent.Rows) - len(x.log) + i
						if added[i].Type != kind || !bytes.Equal(row, intent.Rows[at].Line) {
							t.Fatalf("event %d differs from the first attempt: %s", i, row)
						}
					}
				}
				if _, err = os.Lstat(filepath.Join(dir, pendingFile)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("pending remains")
				}
				if early && x.rows > 0 {
					if _, err = os.Lstat(filepath.Join(filepath.Dir(filepath.Join(dir, x.file)), "conflicts/1.json")); err != nil {
						t.Fatal("the interrupted content is lost", err)
					}
				}

				first, err := x.op.run(s)
				must(t, err)
				files := disk(t, dir)
				again, err := x.op.run(s)
				must(t, err)
				if !reflect.DeepEqual(first, again) {
					t.Fatal("two results for one request")
				}
				unchanged(t, dir, files)
				if log = events(t, s, jia); len(log) != len(before)+1+len(x.log) {
					t.Fatalf("events after the retry: %+v", log)
				}
				for name := range files {
					if strings.Contains(name, ".tmp-") {
						t.Fatal("left over", name)
					}
				}
			})
		}
	}
}

func fsName(preset string) string { return presetDir(preset) + "/v1.json" }

// A journal row that was cut off by a power loss was never acknowledged.
func TestTornAndDamagedRows(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	use(t, s, write("r1", jia, 0, arranged(screens(t, "single"), "float")))
	log := filepath.Join(s.Workspace, "layouts/jia@synthetic", eventLog)
	whole, err := os.ReadFile(log)
	must(t, err)
	must(t, os.WriteFile(log, append(bytes.Clone(whole), `{"seq":2,"at"`...), 0600))
	if len(events(t, s, jia)) != 1 {
		t.Fatal("torn row")
	}
	report := Report{"r2", jia, "fit", oneScreen, json.RawMessage(`{"container":"float","activity":"type"}`)}
	e, err := s.Report(report)
	must(t, err)
	if e.Seq != 2 {
		t.Fatal("sequence", e.Seq)
	}
	if len(events(t, s, jia)) != 2 {
		t.Fatal("the row after a torn one is lost")
	}
	for name, raw := range map[string]string{"gap": strings.Replace(string(whole), `"seq":1`, `"seq":2`, 1), "repeat": string(whole) + strings.Replace(string(whole), `"seq":1`, `"seq":2`, 1), "row": "{}\n"} {
		must(t, os.WriteFile(log, []byte(raw), 0600))
		if _, err = s.Events(jia, 0); !errors.Is(err, ErrDamaged) {
			t.Error("accepted a damaged journal:", name, err)
		}
		if after, _ := os.ReadFile(log); string(after) != raw {
			t.Error("changed a damaged journal")
		}
	}
}

func TestDamagedVersion(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	a := arranged(screens(t, "single"), "float")
	use(t, s, write("r1", jia, 0, a))
	b := a
	b.Discussion.Container = "right"
	use(t, s, write("r2", jia, 1, b))
	file := filepath.Join(s.Workspace, "layouts/jia@synthetic/envs", a.Env, "v1.json")
	raw, err := os.ReadFile(file)
	must(t, err)
	for name, text := range map[string]string{"other study": strings.Replace(string(raw), `"synthetic":true`, `"synthetic":false`, 1), "extra": strings.Replace(string(raw), `{"schema"`, `{"draft":"x","schema"`, 1), "half": string(raw[:40])} {
		must(t, os.WriteFile(file, []byte(text), 0600))
		if _, err = s.Open(jia, a.Env, sites{}); !errors.Is(err, ErrDamaged) {
			t.Error("accepted", name, err)
		}
	}
	must(t, os.Remove(file))
	if _, err = s.Open(jia, a.Env, sites{}); !errors.Is(err, ErrDamaged) {
		t.Error("accepted a missing version", err)
	}
}

func TestDamagedIntent(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	a := arranged(screens(t, "single"), "float")
	next := write("r1", jia, 0, a)
	killed(t, s, operation{Write: &next}, "published")
	dir := filepath.Join(s.Workspace, "layouts/jia@synthetic")
	intent, version := filepath.Join(dir, pendingFile), filepath.Join(dir, "envs", a.Env, "v1.json")
	for _, x := range [][3]string{{intent, `"focus_mode":false`, `"focus_mode":true`}, {intent, `"type":"applied"`, `"type":"handoff"`}, {version, `"focus_mode":false`, `"focus_mode":true`}} {
		file := x[0]
		raw, err := os.ReadFile(file)
		must(t, err)
		changed := strings.Replace(string(raw), x[1], x[2], 1)
		if changed == string(raw) {
			t.Fatal("nothing to change", x[1])
		}
		must(t, os.WriteFile(file, []byte(changed), 0600))
		if _, err = s.Events(jia, 0); !errors.Is(err, ErrDamaged) {
			t.Error("accepted a changed", filepath.Base(file), x[1], err)
		}
		must(t, os.WriteFile(file, raw, 0600))
	}
	if len(events(t, s, jia)) != 1 {
		t.Fatal("not recovered")
	}
	link := fresh(t)
	must(t, os.Mkdir(filepath.Join(link.Workspace, "layouts"), 0700))
	must(t, os.Symlink(dir, filepath.Join(link.Workspace, "layouts/jia@synthetic")))
	if _, err := link.Events(jia, 0); !errors.Is(err, ErrDamaged) {
		t.Error("followed a link", err)
	}
}

// Windows of one study write at the same time from separate processes.
func TestConcurrentWriters(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	a := arranged(screens(t, "single"), "float")
	const n = 8
	errs := make(chan error, n)
	for i := range n {
		w := write(string(rune('a'+i)), jia, 0, a)
		w.Discussion.Right.Width += i
		go func() { _, err := (&Store{Workspace: s.Workspace}).Use(w); errs <- err }()
	}
	won := 0
	for range n {
		if err := <-errs; err == nil {
			won++
		} else if got := collision(t, err).(Used); got.Version != 1 {
			t.Error("latest", got.Version)
		}
	}
	if won != 1 || len(events(t, s, jia)) != 1 {
		t.Fatal("winners", won)
	}
}
