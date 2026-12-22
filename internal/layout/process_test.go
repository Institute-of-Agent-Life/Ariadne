package layout

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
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
	report := Report{"new", jia, "fit", one.Env, json.RawMessage(`{"container":"float","activity":"read"}`)}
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
		{"report", operation{Report: &report}, []string{"fit"}, 1, ""},
	} {
		phases := []string{"pending", "synced"}
		if x.file != "" {
			phases = append(phases, "writing", "before-rename", "renamed", "published")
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
				dir := filepath.Join(s.Workspace, "layouts/jia@synthetic")
				if phase != "renamed" {
					killed(t, s, x.op, phase)
				} else {
					// The new name is there, but its folder was not synced.
					killed(t, s, x.op, "before-rename")
					to := filepath.Join(dir, x.file)
					must(t, os.Rename(filepath.Join(filepath.Dir(to), ".tmp-"+filepath.Base(to)), to))
				}
				early := x.file != "" && (phase == "pending" || phase == "writing" || phase == "before-rename")
				if _, err = os.Lstat(filepath.Join(dir, x.file)); early != errors.Is(err, os.ErrNotExist) {
					t.Fatal("killed at the wrong moment", err)
				}
				var intent pending
				raw, err := os.ReadFile(filepath.Join(dir, pendingFile))
				must(t, err)
				must(t, json.Unmarshal(raw, &intent))

				// Readers see what the next writer will make of it, and leave
				// everything as it is.
				was := disk(t, s.Workspace)
				seen := reads(t, s)
				unchanged(t, s.Workspace, was)
				sealed(t, s.Workspace, func() {
					if again := reads(t, s); again != seen {
						t.Errorf("read-only folder\n%s\n%s", seen, again)
					}
				})
				unchanged(t, s.Workspace, was)

				// What the interrupted writer left may be readable without
				// being durable. The intent stays until everything is synced.
				must(t, json.Unmarshal(raw, &intent))
				needs := []string{"."}
				if x.file != "" {
					folder := path.Dir(x.file)
					if early {
						folder += "/conflicts"
					}
					for ; folder != "."; folder = path.Dir(folder) {
						needs = append(needs, folder)
					}
				}
				if !early {
					for _, r := range intent.Rows {
						needs = append(needs, r.Log)
					}
				}
				other := Report{"other", jia, "fit", one.Env, json.RawMessage(`{"container":"float","activity":"type"}`)}
				for _, name := range needs {
					broken := errors.New("no sync of " + name)
					_, err = (&Store{Workspace: s.Workspace, fault: func(at string) error {
						if at == name {
							return broken
						}
						return nil
					}}).Report(other)
					if left, _ := os.ReadFile(filepath.Join(dir, pendingFile)); !errors.Is(err, broken) || !bytes.Equal(left, raw) {
						t.Fatalf("gave the intent up without a sync of %s: %v", name, err)
					}
				}

				// Another window writes first.
				_, err = s.Report(other)
				must(t, err)
				log := events(t, s, jia)
				added := log[len(before):]
				for i, e := range log {
					if e.Seq != int64(i)+1 {
						t.Fatal("sequence", e)
					}
				}
				if now := reads(t, s); strings.Replace(now, jsonOf(log), jsonOf(log[:len(log)-1]), 1) != seen {
					t.Fatalf("a reader saw another state\nbefore %s\nafter  %s", seen, now)
				}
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
				if x.file != "" {
					copies(t, filepath.Dir(filepath.Join(dir, x.file)), early, intent)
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

// copies expects exactly one copy of an interrupted write, or none.
func copies(t *testing.T, dir string, want bool, intent pending) {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(dir, "conflicts/*.json"))
	must(t, err)
	if !want && len(names) == 0 {
		return
	}
	var kept pending
	if want && len(names) == 1 {
		raw, err := os.ReadFile(names[0])
		must(t, err)
		must(t, json.Unmarshal(raw, &kept))
	}
	if !want || !reflect.DeepEqual(kept, intent) {
		t.Fatalf("copies of the interrupted write: %v", names)
	}
}

// reads calls every reading operation and joins the answers.
func reads(t *testing.T, s *Store) string {
	t.Helper()
	one := screens(t, "single")
	var out []string
	keep := func(v any, err error) {
		t.Helper()
		must(t, err)
		out = append(out, jsonOf(v))
	}
	keep(s.Events(jia, 0))
	keep(s.Open(jia, Env(one), sites{}))
	keep(s.Presets(jia))
	keep(s.Settings(jia))
	keep(s.Feedback(jia))
	if r, err := s.Resolve("lab", ResolvePreset{jia, Env(one), one}); !errors.Is(err, os.ErrNotExist) {
		keep(r, err)
	}
	return strings.Join(out, "\n")
}

// sealed takes the right to write away from the whole tree while fn runs.
func sealed(t *testing.T, dir string, fn func()) {
	t.Helper()
	modes := map[string]os.FileMode{}
	var names []string
	must(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		modes[p], names = info.Mode().Perm(), append(names, p)
		return err
	}))
	defer func() {
		for _, p := range names {
			must(t, os.Chmod(p, modes[p]))
		}
	}()
	for _, p := range slices.Backward(names) {
		must(t, os.Chmod(p, modes[p]&^0222))
	}
	if err := os.WriteFile(filepath.Join(dir, "probe"), nil, 0600); err == nil {
		t.Fatal("this file system ignores the mode, so the test shows nothing")
	}
	fn()
}

// Reading a study or a workspace that has nothing creates nothing.
func TestReadsCreateNothing(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	before := disk(t, s.Workspace)
	empty := reads(t, s)
	unchanged(t, s.Workspace, before)
	sealed(t, s.Workspace, func() { reads(t, s) })

	// A folder that was copied without its lock is still readable.
	use(t, s, write("r1", jia, 0, arranged(screens(t, "single"), "float")))
	full := reads(t, s)
	must(t, os.Remove(filepath.Join(s.Workspace, "layouts/jia@synthetic", lockFile)))
	before = disk(t, s.Workspace)
	if again := reads(t, s); again != full || full == empty {
		t.Fatal("without a lock", again)
	}
	unchanged(t, s.Workspace, before)
}

// A write whose sync fails is not acknowledged. The next writer completes it.
func TestFailedSync(t *testing.T) {
	t.Parallel()
	a := arranged(screens(t, "single"), "float")
	for _, name := range []string{eventLog, "envs/" + a.Env, "envs", "."} {
		s := fresh(t)
		broken := errors.New("no sync")
		once := &Store{Workspace: s.Workspace, fault: func(at string) error {
			if at == name {
				return broken
			}
			return nil
		}}
		if _, err := once.Use(write("r1", jia, 0, a)); !errors.Is(err, broken) {
			t.Fatal(name, err)
		}
		if u := use(t, s, write("r1", jia, 0, a)); u.Version != 1 || len(events(t, s, jia)) != 1 {
			t.Fatalf("%s: %+v", name, u)
		}
		if _, err := os.Lstat(filepath.Join(s.Workspace, "layouts/jia@synthetic", pendingFile)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("pending remains")
		}
	}
}

// The folder of a study is synced until a writer got as far as the lock.
func TestFolderIsDurable(t *testing.T) {
	t.Parallel()
	a := arranged(screens(t, "single"), "float")
	s := fresh(t)
	broken := errors.New("no sync")
	var synced []string
	fail := true
	watched := &Store{Workspace: s.Workspace, fault: func(at string) error {
		synced = append(synced, at)
		if fail {
			return broken
		}
		return nil
	}}
	for i, want := range []bool{true, true, false} {
		synced, fail = nil, i == 0
		_, err := watched.Use(write("r1", jia, 0, a))
		if fail != errors.Is(err, broken) || !fail && err != nil {
			t.Fatal(i, err)
		}
		if slices.Contains(synced, "layouts") != want {
			t.Fatalf("attempt %d synced %v", i, synced)
		}
	}
}

// Two first writers whose studies differ only in case meet between the look
// for the folder and its creation.
func TestFirstWritersOfOneName(t *testing.T) {
	t.Parallel()
	for range 20 {
		s := fresh(t)
		must(t, os.Mkdir(filepath.Join(s.Workspace, "layouts"), 0700))
		var both, done sync.WaitGroup
		both.Add(2)
		errs := map[string]*error{"jia": new(error), "JIA": new(error)}
		report := func(s *Store, id, request string) error {
			_, err := s.Report(Report{request, Study{id, true}, "fit", oneScreen, json.RawMessage(`{"container":"float","activity":"type"}`)})
			return err
		}
		for id, err := range errs {
			met := &Store{Workspace: s.Workspace, stage: func(at string) {
				if at == "listed" {
					both.Done()
					both.Wait()
				}
			}}
			done.Go(func() { *err = report(met, id, "from-"+id) })
		}
		done.Wait()
		won := []string{}
		for id, err := range errs {
			if *err == nil {
				won = append(won, id)
			} else if !errors.Is(*err, ErrInvalid) {
				t.Fatal(id, *err)
			}
		}
		// Where both names can exist, both may step back.
		if len(won) > 1 {
			t.Fatal("two studies share a folder")
		}
		if len(won) == 0 {
			must(t, report(s, "jia", "from-jia"))
			won = append(won, "jia")
		}
		list := events(t, s, Study{won[0], true})
		if len(list) != 1 || list[0].RequestID != "from-"+won[0] {
			t.Fatalf("journal of %s: %+v", won[0], list)
		}
		loser := map[string]string{"jia": "JIA", "JIA": "jia"}[won[0]]
		_, err := s.Events(Study{loser, true}, 0)
		refused(t, err)
	}
}

// The other spelling appears after a reader has looked for its own folder.
func TestReaderOfOneName(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	must(t, os.Mkdir(filepath.Join(s.Workspace, "layouts"), 0700))
	reader := &Store{Workspace: s.Workspace, stage: func(at string) {
		if at == "listed" {
			_, err := s.Report(Report{"r", Study{"JIA", true}, "fit", oneScreen, json.RawMessage(`{"container":"float","activity":"type"}`)})
			must(t, err)
		}
	}}
	if list, err := reader.Events(jia, 0); err != nil || len(list) != 0 {
		t.Fatal("read the events of the other study", list, err)
	}
}

// A reader waits for a writer that is still at work.
func TestReaderWaits(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	a := arranged(screens(t, "single"), "float")
	use(t, s, write("r1", jia, 0, a))
	reached, resume := make(chan bool), make(chan bool)
	slow := &Store{Workspace: s.Workspace, stage: func(at string) {
		if at == "published" {
			reached <- true
			<-resume
		}
	}}
	wrote, read := make(chan error, 1), make(chan []Event, 1)
	go func() { _, err := slow.Use(write("r2", jia, 1, a)); wrote <- err }()
	<-reached
	go func() { list, _ := s.Events(jia, 0); read <- list }()
	select {
	case <-read:
		t.Fatal("read in the middle of a write")
	case <-time.After(200 * time.Millisecond):
	}
	resume <- true
	must(t, <-wrote)
	if list := <-read; len(list) != 2 {
		t.Fatal("events", list)
	}
}

// The two layers of settings are separate folders with the same guarantee.
func TestKilledSettings(t *testing.T) {
	t.Parallel()
	for folder, study := range map[string]*Study{researcher: nil, "jia@synthetic": &jia} {
		for _, phase := range []string{"pending", "writing", "before-rename", "published", "synced"} {
			t.Run(folder+"/"+phase, func(t *testing.T) {
				t.Parallel()
				s := fresh(t)
				change := set("new", study, 0, Settings{Preview: "immediate"})
				killed(t, s, operation{Set: &change}, phase)
				dir := filepath.Join(s.Workspace, "layouts", folder)
				var intent pending
				raw, err := os.ReadFile(filepath.Join(dir, pendingFile))
				must(t, err)
				must(t, json.Unmarshal(raw, &intent))
				layer := func() Layer {
					e := effective(t, s, jia)
					if study == nil {
						return e.Researcher
					}
					return e.Study
				}
				early, version := phase != "published" && phase != "synced", 1
				if early {
					version = 0
				}
				was := disk(t, s.Workspace)
				if l := layer(); l.Version != version {
					t.Fatal("version for a reader", l)
				}
				unchanged(t, s.Workspace, was)
				// A late window fails, and its attempt finishes the first one.
				for range 2 {
					_, err = s.Set(set("late", study, 7, Settings{IdleSeconds: 9}))
					if l := collision(t, err).(Layer); l.Version != version {
						t.Fatal("version for a writer", l)
					}
					copies(t, filepath.Join(dir, "settings"), early, intent)
				}
				l, err := s.Set(change)
				must(t, err)
				if l.Version != 1 || l.Settings.Preview != "immediate" || layer().Version != 1 {
					t.Fatal("after the retry", l)
				}
				stored, err := os.ReadFile(filepath.Join(dir, "settings/v1.json"))
				must(t, err)
				if !early && string(stored) != string(intent.Body) {
					t.Fatal("the published version changed")
				}
				if others, _ := filepath.Glob(filepath.Join(s.Workspace, "layouts/*")); len(others) != 1 {
					t.Fatal("touched another layer", others)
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
	if raw, _ := os.ReadFile(log); len(raw) == len(whole) {
		t.Fatal("a reader repaired the journal")
	}
	report := Report{"r2", jia, "fit", oneScreen, json.RawMessage(`{"container":"float","activity":"type"}`)}
	broken, failed := errors.New("no sync"), false
	once := &Store{Workspace: s.Workspace, fault: func(string) error {
		if failed {
			return nil
		}
		failed = true
		return broken
	}}
	if _, err = once.Report(report); !errors.Is(err, broken) || len(events(t, s, jia)) != 1 {
		t.Fatal("went on after a failed repair", err)
	}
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

// Rows that are whole one by one can still contradict each other.
func TestContradictingJournals(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	one := arranged(screens(t, "single"), "float")
	l := use(t, s, write("r1", jia, 0, one)).Layout
	save(t, s, "p1", "lab", 0, *l)
	_, err := s.Suggest(suggestion("s1", jia))
	must(t, err)
	dir := filepath.Join(s.Workspace, "layouts/jia@synthetic")
	report := func() error {
		_, err := s.Report(Report{"r2", jia, "fit", oneScreen, json.RawMessage(`{"container":"float","activity":"type"}`)})
		return err
	}
	resolve := func() error {
		_, err := s.Resolve("lab", ResolvePreset{jia, one.Env, one.Displays})
		return err
	}
	for _, x := range []struct {
		log, old, new string
		do            func() error
	}{
		{presetLog, `"request_id":"p1"`, `"request_id":"r1"`, report},
		{feedbackLog, `"type":"shown"`, `"type":"response"`, report},
		{feedbackLog, `"request_id":"show-s1"`, `"request_id":"show-s2"`, report},
		{eventLog, `"version":1`, `"version":9`, resolve},
	} {
		file := filepath.Join(dir, x.log)
		raw, err := os.ReadFile(file)
		must(t, err)
		changed := strings.Replace(string(raw), x.old, x.new, 1)
		if changed == string(raw) {
			t.Fatal("nothing to change", x.old)
		}
		must(t, os.WriteFile(file, []byte(changed), 0600))
		before := disk(t, s.Workspace)
		if err = x.do(); !errors.Is(err, ErrDamaged) {
			t.Error("accepted", x.new, err)
		}
		unchanged(t, s.Workspace, before)
		must(t, os.WriteFile(file, raw, 0600))
	}
	must(t, resolve())
	must(t, report())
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
	// A row of the interrupted write is there, but not as it was announced.
	// The first recovery is itself killed after its row.
	next = write("r2", jia, 1, a)
	killed(t, s, operation{Write: &next}, "row")
	if len(events(t, s, jia)) != 1 {
		t.Fatal("not recovered after a killed recovery")
	}
	killed(t, s, operation{Write: &next}, "row")
	log := filepath.Join(dir, eventLog)
	raw, err := os.ReadFile(log)
	must(t, err)
	must(t, os.WriteFile(log, bytes.Replace(raw, []byte(`"version":2`), []byte(`"version":3`), 1), 0600))
	if _, err = s.Events(jia, 0); !errors.Is(err, ErrDamaged) {
		t.Error("accepted another row than the announced one", err)
	}
	must(t, os.WriteFile(log, raw, 0600))
	if len(events(t, s, jia)) != 2 {
		t.Fatal("not recovered after the row")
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
