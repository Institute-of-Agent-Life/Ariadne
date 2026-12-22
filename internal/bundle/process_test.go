package bundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

type worker struct {
	Runs, Work, Point string
	Q                 ExportRequest
}

func TestPublisher(t *testing.T) {
	raw := os.Getenv("BUNDLE_WORKER")
	if raw == "" {
		return
	}
	var a worker
	t04.Must(t, json.Unmarshal([]byte(raw), &a))
	stop := func(boundary string) {
		if a.Point == boundary {
			// Darwin can return from kill before the signal is delivered.
			// Do not run the next file operation while termination is pending.
			t04.Must(t, syscall.Kill(os.Getpid(), syscall.SIGKILL))
			select {}
		}
	}
	w := writer{rename: func(r *os.Root, from, to string) error {
		e := r.Rename(from, to)
		if e != nil {
			return e
		}
		if strings.HasSuffix(to, ".zip") {
			stop("rename")
		} else {
			data, e := r.ReadFile(to)
			t04.Must(t, e)
			var rec record
			t04.Must(t, json.Unmarshal(data, &rec))
			stop(rec.State)
		}
		return nil
	}, create: func(r *os.Root, name string, mode int, perm os.FileMode) (*os.File, error) {
		stop("copy")
		if a.Point == "pause" {
			t04.Write(t, a.Work+"/bundles/paused", []byte("y"))
			for i := 0; i < 3000; i++ {
				if _, e := os.Stat(a.Work + "/bundles/release"); e == nil {
					return r.OpenFile(name, mode, perm)
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatal("pause timeout")
		}
		return r.OpenFile(name, mode, perm)
	}}
	result, e := w.publish(a.Runs, a.Work, a.Q)
	if e != nil {
		if x, ok := e.(*Error); ok && x.StatusCode() == 409 {
			fmt.Println("409")
			return
		}
		t.Fatalf("%#v", e)
	}
	fmt.Println(result.SHA256)
}

func launch(t *testing.T, a worker) func(bool) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestPublisher$")
	cmd.Env = append(os.Environ(), "BUNDLE_WORKER="+string(t04.JSON(t, a)))
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	t04.Must(t, cmd.Start())
	return func(kill bool) string {
		t.Helper()
		e := cmd.Wait()
		if kill {
			if e == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("expected SIGKILL %v %s", e, out.String())
			}
			return ""
		}
		if e != nil {
			t.Fatal(e, out.String())
		}
		return strings.Fields(out.String())[0]
	}
}

func processes(t *testing.T, f *study.Fixture, q Request) {
	// Another legitimate study, with a different record schema, no derived
	// runs, an empty comparisons directory and no P05 history.
	runs, w := t.TempDir(), t.TempDir()
	id := f.IDs["t01"]
	q.Study.ID = "t01"
	t04.Copy(t, runs+"/"+id, f.Runs+"/"+id)
	for row := range bytes.SplitAfterSeq(t04.Read(t, f.Runs+"/RECEIPTS.jsonl"), []byte("\n")) {
		if bytes.Contains(row, []byte(id)) {
			t04.Write(t, runs+"/RECEIPTS.jsonl", row)
		}
	}
	t04.Must(t, os.Mkdir(w+"/comparisons", 0700))
	t04.Write(t, w+"/._ignored", []byte("ignored"))
	plan, e := Preview(runs, w, q)
	t04.Must(t, e)
	time.Sleep(time.Millisecond * 10)
	again, e := Preview(runs, w, q)
	t04.Must(t, e)
	if plan.PreviewSHA256 != again.PreviewSHA256 {
		t.Fatal("unstable digest")
	}
	job := func(id, point string) worker { return worker{runs, w, point, ExportRequest{q, id, plan.PreviewSHA256}} }
	for _, point := range []string{"reserved", "copy", "rename", "done", "missing", "tampered"} {
		a := job(point, point)
		file := w + "/bundles/" + point + ".zip"
		if point == "missing" || point == "tampered" {
			a.Point = "rename"
		}
		launch(t, a)(true)
		var rec record
		t04.Must(t, json.Unmarshal(t04.Read(t, w+"/bundles/"+point+".json"), &rec))
		state := "reserved"
		if point == "done" {
			state = "done"
		}
		if rec.State != state || rec.PreviewSHA256 != plan.PreviewSHA256 {
			t.Fatal("wrong interruption state", point, rec.State)
		}
		_, err := os.Stat(file)
		if point == "reserved" || point == "copy" {
			if !os.IsNotExist(err) {
				t.Fatal("unexpected publication", point, err)
			}
			if point == "copy" && !bytes.Equal(t04.Read(t, w+"/bundles/.staging/"+point+"/runs/"+id+"/run.json"), t04.Read(t, runs+"/"+id+"/run.json")) {
				t.Fatal("snapshot not copied")
			}
		} else {
			t04.Must(t, err)
		}
		if point == "missing" || point == "tampered" {
			replaceMember(t, file, file, "runs/"+id+"/run.json", point == "missing")
		}
		a.Point = ""
		got := launch(t, a)(false)
		raw := t04.Read(t, file)
		ar, e := unpack(raw)
		t04.Must(t, e)
		if got != t04.SHA(raw) || !ar.matches(a.Q) {
			t.Fatal("recovery trusted manifest", point)
		}
	}
	for _, name := range []string{"same", "different", "independent", "delay"} {
		a, b := job(name, ""), job(name, "")
		switch name {
		case "different":
			b.Q.Settings.IncludeRaw = false
			p, e := Preview(runs, w, b.Q.Request)
			t04.Must(t, e)
			b.Q.PreviewSHA256 = p.PreviewSHA256
		case "independent":
			b.Q.RequestID += "2"
		case "delay":
			a.Point = "reserved"
			launch(t, a)(true)
			a.Point = "pause"
		}
		left := launch(t, a)
		if name == "delay" {
			for i := 0; ; i++ {
				if _, e := os.Stat(w + "/bundles/paused"); e == nil {
					break
				}
				if i > 3000 {
					t.Fatal("no staged snapshot")
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		right := launch(t, b)
		if name == "delay" {
			if launch(t, job("other", ""))(false) == "409" {
				t.Fatal("other request blocked")
			}
			t04.Write(t, w+"/unclassified", []byte("concurrent change"))
			t04.Write(t, w+"/bundles/release", []byte("ok"))
		}
		l, r := left(false), right(false)
		switch name {
		case "different":
			if (l == "409") == (r == "409") {
				t.Fatal(l, r)
			}
		case "independent":
			if l != t04.SHA(t04.Read(t, w+"/bundles/independent.zip")) || r != t04.SHA(t04.Read(t, w+"/bundles/independent2.zip")) {
				t.Fatal(l, r)
			}
		default:
			if l != r || len(l) != 64 {
				t.Fatal(name, l, r)
			}
		}
	}
	_, e = Export(runs, w, job("changed", "").Q)
	verifyErr(t, e, Conflict, "preview_sha256")
	t04.Must(t, os.Remove(w+"/unclassified"))
	_, e = Export(runs, w, job("changed", "").Q)
	t04.Must(t, e)
}
