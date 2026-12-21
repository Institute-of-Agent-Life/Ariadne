package notes

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

type reply struct {
	Version  *Version
	Conflict *Conflict
}

func childProcess(t *testing.T) {
	dir := os.Getenv("P05_NOTE_DIR")
	if dir == "" {
		return
	}
	var w Write
	if err := json.NewDecoder(os.Stdin).Decode(&w); err != nil {
		t.Fatal(err)
	}
	var out reply
	v, e := locked(dir, func(r *os.Root) (*Version, error) {
		return save(r, w, func(stage string) {
			if stage == os.Getenv("P05_KILL") {
				if err := json.NewEncoder(os.Stdout).Encode(stage); err != nil {
					t.Fatal(err)
				}
				io.Copy(io.Discard, os.Stdin)
				t.Fatal("parent closed kill gate")
			}
		})
	})
	if e != nil && !errors.As(e, &out.Conflict) {
		t.Fatal(e)
	}
	out.Version = v
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		t.Fatal(err)
	}
}
func TestNoteProcesses(t *testing.T) {
	if os.Getenv("P05_NOTE_DIR") != "" {
		childProcess(t)
		return
	}
	for _, phase := range []string{"race", "same-id", "writing", "before-rename", "published"} {
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			start := func(kill string) func(string) func() reply {
				bin, e := os.Executable()
				if e != nil {
					t.Fatal(e)
				}
				c := exec.Command(bin, "-test.run=^TestNoteProcesses$")
				c.Env = append(os.Environ(), "P05_NOTE_DIR="+dir, "P05_KILL="+kill)
				var b bytes.Buffer
				var ready io.ReadCloser
				if kill != "" {
					ready, e = c.StdoutPipe()
					if e != nil {
						t.Fatal(e)
					}
				} else {
					c.Stdout = &b
				}
				pipe, e := c.StdinPipe()
				if e != nil {
					t.Fatal(e)
				}
				if e = c.Start(); e != nil {
					t.Fatal(e)
				}
				t.Cleanup(func() {
					if c.ProcessState == nil {
						c.Process.Kill()
						c.Wait()
					}
				})
				return func(id string) func() reply {
					w := req(id)
					if phase == "same-id" {
						w.RequestID = "same"
					}
					if e := json.NewEncoder(pipe).Encode(w); e != nil {
						t.Fatal(e)
					}
					if kill != "" {
						var at string
						if err := json.NewDecoder(ready).Decode(&at); err != nil || at != kill {
							t.Fatal("kill point", err)
						}
						if err := c.Process.Signal(syscall.SIGKILL); err != nil {
							t.Fatal(err)
						}
					} else {
						pipe.Close()
					}
					return func() reply {
						e := c.Wait()
						var r reply
						if !errors.Is(c.Process.Signal(syscall.Signal(0)), os.ErrProcessDone) {
							t.Fatal("child still live")
						}
						if kill != "" {
							if e == nil || c.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
								t.Fatal("kill", e)
							}
						} else if e != nil || json.NewDecoder(&b).Decode(&r) != nil {
							t.Fatal("child", e)
						}
						return r
					}
				}
			}
			other := "a"
			if phase == "race" || phase == "same-id" {
				other = "b"
			} else {
				start(phase)("a")()
			}
			a, b := start(""), start("")
			x, y := a("a"), b(other)
			l, r := x(), y()
			if l.Conflict != nil {
				l, r = r, l
			}
			if l.Version == nil || l.Version.Version != 1 {
				t.Fatal("no winner")
			}
			if phase == "race" || phase == "same-id" {
				if r.Conflict == nil || *r.Conflict.Latest != *l.Version {
					t.Fatal("missing current version")
				}
			} else if r.Version == nil || *r.Version != *l.Version {
				t.Fatal("false conflict")
			}
			if phase == "same-id" {
				rejected := req("a")
				if l.Version.Text == rejected.Text {
					rejected = req("b")
				}
				rejected.RequestID = "same"
				checkNoteConflict(t, dir, rejected, l.Version)
			}
			latest, e := Read(dir, req("a").Key, 0)
			if e != nil || *latest != *l.Version {
				t.Fatal("duplicate", e)
			}
		})
	}
}
