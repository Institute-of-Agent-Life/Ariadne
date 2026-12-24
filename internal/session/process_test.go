package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
)

type operation struct {
	Write     *Write
	Event     *Event
	Kill      string
	DeepField string
	Depth     int
}
type outcome struct {
	Version  *Version
	Event    *Event
	Conflict *Conflict
}

// Re-exec with stdin as a start gate. Only test binaries install a kill hook.
func childProcess(t *testing.T) {
	if os.Getenv("P05_WORK") == "" {
		return
	}
	var op operation
	must(t, json.NewDecoder(os.Stdin).Decode(&op))
	s := &Store{Workspace: os.Getenv("P05_WORK"), Study: t01, stage: func(at string) {
		if op.Kill == at {
			// Remain inside the hook with the lock held until the parent
			// observes this exact phase and sends SIGKILL.
			must(t, json.NewEncoder(os.Stdout).Encode(at))
			io.Copy(io.Discard, os.Stdin)
			t.Fatal("parent closed kill gate")
		}
	}}
	var out outcome
	var err error
	if op.DeepField != "" {
		w := deepWrite(op.DeepField, op.Depth, true)
		op.Write = &w
	}
	if op.Write != nil {
		out.Version, out.Event, err = s.WriteBreakpoint(*op.Write)
	} else {
		var ev Event
		ev, err = s.Append(*op.Event)
		out.Event = &ev
	}
	if err != nil && !errors.As(err, &out.Conflict) {
		t.Fatal(err)
	}
	must(t, json.NewEncoder(os.Stdout).Encode(out))
}
func workers(t *testing.T, s *Store, ops ...operation) []outcome {
	t.Helper()
	bin, e := os.Executable()
	must(t, e)
	out := make([]outcome, len(ops))
	type worker struct {
		cmd   *exec.Cmd
		buf   bytes.Buffer
		start *os.File
		ready io.ReadCloser
	}
	ws := make([]worker, len(ops))
	for i := range ops {
		w := &ws[i]
		cmd := exec.Command(bin, "-test.run=^TestCrashRetry$")
		cmd.Env = append(os.Environ(), "P05_WORK="+s.Workspace)
		input, start, err := os.Pipe()
		must(t, err)
		w.cmd = cmd
		w.start = start
		cmd.Stdin = input
		if ops[i].Kill != "" {
			w.ready, err = cmd.StdoutPipe()
			must(t, err)
		} else {
			cmd.Stdout = &w.buf
		}
		cmd.Stderr = &w.buf
		must(t, cmd.Start())
		input.Close()
		defer func() {
			start.Close()
			if cmd.ProcessState == nil {
				cmd.Process.Kill()
				cmd.Wait()
			}
		}()
	}
	for i, op := range ops {
		must(t, json.NewEncoder(ws[i].start).Encode(op))
		if op.Kill != "" {
			var at string
			must(t, json.NewDecoder(ws[i].ready).Decode(&at))
			if at != op.Kill {
				t.Fatal("wrong kill point", at)
			}
			must(t, ws[i].cmd.Process.Signal(syscall.SIGKILL))
		} else {
			must(t, ws[i].start.Close())
		}
	}
	for i, op := range ops {
		w := &ws[i]
		err := w.cmd.Wait()
		if op.Kill != "" {
			if err == nil || w.cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal("did not reach", op.Kill, err)
			}
		} else {
			must(t, err)
			must(t, json.NewDecoder(&w.buf).Decode(&out[i]))
		}
		if !errors.Is(w.cmd.Process.Signal(syscall.Signal(0)), os.ErrProcessDone) {
			t.Fatal("child still live")
		}
	}
	return out
}
func TestCrashRetry(t *testing.T) {
	if os.Getenv("P05_WORK") != "" {
		childProcess(t)
		return
	}
	for _, phase := range []string{"writing", "before-rename", "published", "appended"} {
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			w := edit("old", "base", 1)
			workers(t, s, operation{Write: &w, Kill: phase})
			dir := filepath.Join(s.Workspace, "sessions/t01@synthetic")
			var p []pending
			raw, e := os.ReadFile(filepath.Join(dir, "pending.json"))
			must(t, e)
			must(t, json.Unmarshal(raw, &p))
			if len(p) != 1 {
				t.Fatal("pending count")
			}
			versionPath := filepath.Join(s.Workspace, p[0].Path)
			if phase == "before-rename" || phase == "writing" {
				if _, err := os.Lstat(versionPath); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("published before kill")
				}
				temp := data(t, filepath.Join(filepath.Dir(versionPath), ".tmp-v1.json"))
				size := len(marshal(t, p[0].Version))
				if phase == "writing" {
					size /= 2
				}
				if len(temp) != size {
					t.Fatal("wrong interrupt offset", len(temp), size)
				}
			} else if !bytes.Equal(data(t, versionPath), marshal(t, p[0].Version)) {
				t.Fatal("not published")
			}
			line := data(t, filepath.Join(dir, "activity.jsonl"))
			if phase == "appended" {
				if !bytes.Equal(line, append(marshal(t, p[0].Event), '\n')) {
					t.Fatal("wrong appended event")
				}
			} else if len(line) != 0 {
				t.Fatal("early event")
			}
			op := operation{Write: &w}
			res := workers(t, s, op, op)
			log, e := s.Events()
			must(t, e)
			vs, e := s.ListBreakpoints()
			must(t, e)
			if len(log) != 1 || len(vs) != 1 || vs[0].Version != 1 || log[0].RequestID != "old" || res[0].Conflict != nil || !reflect.DeepEqual(res[0], res[1]) || !reflect.DeepEqual(*res[0].Event, log[0]) {
				t.Fatal("duplicate, missing or false conflict")
			}
			if (phase == "published" || phase == "appended") && !reflect.DeepEqual(p[0].Event, log[0]) {
				t.Fatal("pending time changed")
			}
			if _, err := os.Lstat(filepath.Join(dir, "pending.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("pending remains")
			}
			bp := filepath.Join(dir, "breakpoints/bp")
			files, e := os.ReadDir(bp)
			must(t, e)
			for _, f := range files {
				if strings.HasPrefix(f.Name(), ".tmp-") {
					t.Fatal("temp remains")
				}
			}
			if phase == "writing" || phase == "before-rename" {
				b, e := os.ReadFile(filepath.Join(bp, "conflicts/1.json"))
				must(t, e)
				var v Version
				must(t, json.Unmarshal(b, &v))
				if !reflect.DeepEqual(v, vs[0]) {
					t.Fatal("discarded interrupted draft")
				}
			}
		})
	}
}
func TestPendingOrdering(t *testing.T) {
	for _, kind := range []string{"mark", "classes", "next"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			run := func(crash bool) []Event {
				s := fresh(t)
				w := edit("old", "base", 1)
				op := operation{Write: &w}
				if crash {
					op.Kill = "published"
				}
				workers(t, s, op)
				m := mark("m", 0)
				c := event("classes", "classes_set")
				c.Classes = Classes{"edit": Browse}
				c.ClassesBase = new(int64)
				next := edit("new", "other", 2)
				nextOp := map[string]operation{"mark": {Event: &m}, "classes": {Event: &c}, "next": {Write: &next}}[kind]
				if workers(t, s, nextOp)[0].Conflict != nil {
					t.Fatal("pending blocked new operation")
				}
				op.Kill = ""
				for _, r := range workers(t, s, op, op) {
					if r.Conflict != nil || r.Event.Seq != 1 {
						t.Fatal("late retry")
					}
				}
				log, e := s.Events()
				must(t, e)
				if len(log) != 2 || log[0].RequestID != "old" {
					t.Fatal("order")
				}
				for i := range log {
					log[i].At = ""
				}
				return log
			}
			a, b := run(true), run(false)
			if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(Fold(a), Fold(b)) {
				t.Fatal("recovery reordered events")
			}
			if kind == "mark" && Fold(a).Mark.State != Active || kind == "classes" && Resolve(Fold(a)).Seq != 1 {
				t.Fatal("retroactive control")
			}
		})
	}
}
func TestTwoProcesses(t *testing.T) {
	for _, kind := range []string{"mark", "breakpoint"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			put(t, s, edit("initial", "base", 1))
			op := func(id string) operation {
				if kind == "mark" {
					m := mark(id, 0)
					return operation{Event: &m}
				}
				w := edit(id, "base", 2)
				w.Editor.Fields["text"] = json.RawMessage(`"` + id + `"`)
				return operation{Write: &w}
			}
			r := workers(t, s, op("a"), op("b"))
			if r[0].Conflict != nil {
				slices.Reverse(r)
			}
			if r[0].Conflict != nil || r[1].Conflict == nil {
				t.Fatal("expected one 409")
			}
			if kind == "mark" {
				if r[1].Conflict.Mark.ID != r[0].Event.MarkID || r[1].Conflict.MarkVersion != 2 {
					t.Fatal("missing current mark")
				}
			} else {
				if !reflect.DeepEqual(r[0].Version, r[1].Conflict.Latest) {
					t.Fatal("missing latest")
				}
				data, e := os.ReadFile(filepath.Join(s.Workspace, "sessions/t01@synthetic/breakpoints/bp/conflicts/1.json"))
				must(t, e)
				var v Version
				must(t, json.Unmarshal(data, &v))
				if v.RequestID == r[0].Version.RequestID || string(v.Editor.Fields["text"]) != `"`+v.RequestID+`"` {
					t.Fatal("lost rejected draft")
				}
			}
			log, e := s.Events()
			must(t, e)
			if len(log) != 2 {
				t.Fatal("unexpected event")
			}
		})
	}
}
