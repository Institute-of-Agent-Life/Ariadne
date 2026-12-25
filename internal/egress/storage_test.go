package egress

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func send(c *Catalog, s *jobs.Store, id string, a Access, publish bool) (Record, error) {
	if publish {
		return c.Publish(s, id, a, Report{Run: c.run.ID, Units: []string{"03-2025-03", "01-2025-03", "02-2025-03"}})
	}
	return c.Stage(s, id, a, []Reference{template})
}

type childArgs struct {
	Runs, Run, Workspace, ID, Point string
	Access                          Access
	Publish                         bool
}

func TestDeliveryProcess(t *testing.T) {
	raw := os.Getenv("ARIADNE_EGRESS_TEST")
	if raw == "" {
		return
	}
	var arg childArgs
	must(t, json.Unmarshal([]byte(raw), &arg))
	root, e := os.OpenRoot(arg.Workspace)
	must(t, e)
	defer root.Close()
	c, e := Open(arg.Runs, arg.Run, fields)
	must(t, e)
	c.fault = func(point string) {
		if point == arg.Point {
			must(t, syscall.Kill(os.Getpid(), syscall.SIGKILL))
			// Kill returns before the signal is delivered. Take no further step.
			time.Sleep(time.Minute)
		}
	}
	fmt.Print("ready")
	_, e = io.Copy(io.Discard, os.Stdin)
	must(t, e)
	r, e := send(c, &jobs.Store{Root: root}, arg.ID, arg.Access, arg.Publish)
	if (errors.Is(e, ErrRestricted) || errors.Is(e, jobs.ErrUnverified)) && !r.Passed {
		fmt.Print("denied")
		return
	}
	must(t, e)
	if !r.Passed {
		t.Fatal("not committed")
	}
	fmt.Print("accepted")
}
func launch(t *testing.T, c *Catalog, s *jobs.Store, id string, a Access, publish bool, point string) (func(), func() bool) {
	t.Helper()
	exe, e := os.Executable()
	must(t, e)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestDeliveryProcess$")
	arg := childArgs{c.runs, c.run.ID, s.Root.Name(), id, point, a, publish}
	cmd.Env = append(os.Environ(), "ARIADNE_EGRESS_TEST="+string(jsonBytes(arg)), "GORACE=atexit_sleep_ms=0")
	var errbuf bytes.Buffer
	cmd.Stderr = &errbuf
	gate, e := cmd.StdinPipe()
	must(t, e)
	out, e := cmd.StdoutPipe()
	must(t, e)
	must(t, cmd.Start())
	t.Cleanup(func() {
		cancel()
		if cmd.ProcessState == nil {
			cmd.Wait()
		}
	})
	ready := make([]byte, 5)
	if _, e = io.ReadFull(out, ready); e != nil || string(ready) != "ready" {
		t.Fatalf("child: %q %v", ready, e)
	}
	return func() { must(t, gate.Close()) }, func() bool {
		t.Helper()
		rest, e := io.ReadAll(out)
		must(t, e)
		e = cmd.Wait()
		if point != "" {
			if e == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL || ctx.Err() != nil {
				t.Fatalf("not killed at %s: %v %s %s", point, e, rest, errbuf.String())
			}
			return false
		}
		if e != nil || !bytes.HasPrefix(rest, []byte("accepted")) && !bytes.HasPrefix(rest, []byte("denied")) {
			t.Fatalf("%v %s %s", e, rest, errbuf.String())
		}
		return bytes.HasPrefix(rest, []byte("accepted"))
	}
}

func TestGrantRace(t *testing.T) {
	c := fixture(t)
	s := workspace(t)
	a := selectText(t, s, c, pick{"c00001", 2, 4})
	grant(t, s, c, a, 1)
	if _, e := c.Stage(s, "bad", a, []Reference{{Kind: "unknown"}}); e == nil {
		t.Fatal("invalid ref")
	}
	go1, wait1 := launch(t, c, s, "one", a, false, "")
	go2, wait2 := launch(t, c, s, "two", a, false, "")
	go1()
	go2()
	first, second := wait1(), wait2()
	if first == second {
		t.Fatal(first, second)
	}
	for _, id := range []string{"one", "two"} {
		r, e := send(c, s, id, a, false)
		if r.Passed != (id == "one" && first || id == "two" && second) || r.Passed != (e == nil) || !bytes.Equal(jsonBytes(r), read(t, s, receipt(id))) {
			t.Fatal(id, r, e)
		}
	}
	t.Logf("count=1 one=%v two=%v", first, second)
}

func TestRecovery(t *testing.T) {
	c := fixture(t)
	for _, pub := range []bool{true, false} {
		points := []string{"requested", "writing", "staged", "renamed", "before-record"}
		if pub {
			points = []string{"writing", "half-ledger", "appended", "renamed", "before-record"}
		}
		ctrl := workspace(t)
		expected := map[string][]byte{}
		auth := selectText(t, ctrl, c, pick{"c00001", 2, 4})
		grant(t, ctrl, c, auth, 2)
		for _, id := range []string{"other", "original"} {
			r, e := send(c, ctrl, id, auth, pub)
			must(t, e)
			expected[id] = read(t, ctrl, content(id))
			if pub && r.LedgerSHA256 == "" {
				t.Fatal("missing ledger")
			}
		}
		for _, point := range points {
			t.Run(fmt.Sprintf("ledger-%t/%s", pub, point), func(t *testing.T) {
				s := workspace(t)
				a := selectText(t, s, c, pick{"c00001", 2, 4})
				grant(t, s, c, a, 2)
				release, wait := launch(t, c, s, "original", a, pub, point)
				release()
				wait()
				if _, e := s.Root.Stat(receipt("original")); !os.IsNotExist(e) {
					t.Fatal("premature receipt")
				}
				req := read(t, s, requestPath("original"))
				reopened, e := os.OpenRoot(s.Root.Name())
				must(t, e)
				defer reopened.Close()
				s = &jobs.Store{Root: reopened}
				for _, id := range []string{"other", "original"} {
					if id == "original" {
						if _, e := c.Stage(s, id, a, []Reference{{Kind: "copy", Seed: "changed"}}); !errors.Is(e, jobs.ErrConflict) {
							t.Fatal("conflict", e)
						}
					}
					r, e := send(c, s, id, a, pub)
					must(t, e)
					if !bytes.Equal(expected[id], read(t, s, content(id))) {
						t.Fatal("different disclosure")
					}
					again, e := send(c, s, id, a, pub)
					must(t, e)
					if r != again || !bytes.Equal(req, read(t, s, requestPath("original"))) {
						t.Fatal("changed request or receipt")
					}
				}
				if _, e := send(c, s, "third", a, pub); !errors.Is(e, ErrRestricted) {
					t.Fatal("double charge or free grant", e)
				}
				if pub {
					seen := map[string]bool{}
					for _, line := range bytes.Split(bytes.TrimSpace(read(t, s, ledger(a.Recipient))), []byte("\n")) {
						var row entry
						must(t, json.Unmarshal(line, &row))
						if seen[hash(line)] || len(row.Cells) != 3 {
							t.Fatal("duplicate or split ledger", row.ID)
						}
						seen[hash(line)] = true
					}
					if len(seen) != 2 {
						t.Fatal(seen)
					}
				} else if _, e := s.Root.Stat(ledger(a.Recipient)); !os.IsNotExist(e) {
					t.Fatal("unexpected ledger")
				}
			})
		}
	}
}

func snapshot(t *testing.T, s *jobs.Store) map[string]string {
	out := map[string]string{}
	must(t, fs.WalkDir(s.Root.FS(), "egress", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			out[path] = hash(read(t, s, path))
		}
		return nil
	}))
	return out
}
func TestAudit(t *testing.T) {
	c := fixture(t)
	s := workspace(t)
	must(t, s.Root.MkdirAll("egress/requests", 0700))
	must(t, s.Root.WriteFile(requestPath("first"), []byte(`{"schema":"ariadne.egress/v1","id":`), 0600))
	for _, id := range []string{"first", "second", "third"} {
		_, e := send(c, s, id, summary, true)
		must(t, e)
	}
	path := ledger(summary.Recipient)
	orig := read(t, s, path)
	lines := bytes.Split(orig, []byte("\n"))
	for _, tc := range []struct {
		test, path string
		bad        []byte
	}{
		{"old-receipt", receipt("first"), []byte(`{"passed":true}`)},
		{"old-ledger", path, []byte("{\"Study\":\"t01\"}\n")},
		{"old-request", requestPath("first"), []byte("{}")},
		{"middle", path, bytes.Replace(orig, lines[1], []byte("bad"), 1)},
		{"missing-newline", path, orig[:len(orig)-1]},
		{"half", path, orig[:len(orig)-len(lines[2])/2]},
		{"missing", path, orig[:len(orig)-len(lines[2])-1]},
	} {
		t.Run(tc.test, func(t *testing.T) {
			previous := read(t, s, tc.path)
			must(t, s.Root.WriteFile(tc.path, tc.bad, 0600))
			before := snapshot(t, s)
			_, e := send(c, s, "check", other, false)
			if e == nil || !strings.Contains(e.Error(), tc.path) || !maps.Equal(before, snapshot(t, s)) {
				t.Fatal(tc.test, e)
			}
			must(t, s.Root.WriteFile(tc.path, previous, 0600))
			_, e = send(c, s, "check", other, false)
			must(t, e)
		})
	}
}
