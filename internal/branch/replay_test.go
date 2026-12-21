package branch

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

var errStopped = errors.New("simulated interruption")

func stopAt(at string) func(string) error {
	return func(stage string) error {
		if stage == at {
			return errStopped
		}
		return nil
	}
}
func (f *fixture) reopen(t *testing.T) {
	t.Helper()
	f.Close()
	d, err := Open(f.runs, f.work)
	must(t, err)
	f.Dispatcher = d
}
func (f *fixture) independent(t *testing.T, id string) Request {
	t.Helper()
	in := input(f.base, "batch", "", Change{Lever: "dedupe", Old: "merge", New: "keep"})
	in.RequestID = id
	return f.authorize(t, f.propose(t, in))
}

func TestRegistrationInterrupted(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	for _, stage := range []string{"register-created", "register-writing", "registered"} {
		t.Run(stage, func(t *testing.T) {
			req := f.independent(t, stage)
			ledger := filepath.Join(f.runs, "RECEIPTS.jsonl")
			before := read(t, ledger)
			f.interrupt = stopAt(stage)
			_, e := f.Run(req)
			f.interrupt = nil
			if !errors.Is(e, errStopped) {
				t.Fatalf("%s: unguarded execution, err=%v", stage, e)
			}
			f.reopen(t)
			if r, e := f.Run(req); e == nil && r.Status != "interrupted" && !(stage == "registered" && r.Status == "abandoned") {
				t.Fatalf("reran interrupted request %v", r)
			}
			if !bytes.Equal(before, read(t, ledger)) {
				t.Fatal("registration started a run")
			}
			// A registration alone has no reserved quota.
			uses, e := list(f.Dispatcher.work, Binding{Authorization: req.Authorization}.uses())
			must(t, e)
			if len(uses) != 0 {
				t.Fatal("debited before reservation", uses)
			}
			req.RequestID += "-fresh"
			f.execute(t, req, 0)
			f.execute(t, f.independent(t, stage+"-independent"), 0)
		})
	}
}
func TestRegistrationIsolation(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"empty", "truncated"} {
		t.Run(state, func(t *testing.T) {
			f := setup(t, "v86", "merge", nil)
			req := f.independent(t, "bad")
			path := filepath.Join(f.work, "requests", "bad.json")
			must(t, os.MkdirAll(filepath.Dir(path), 0700))
			var data []byte
			if state == "truncated" {
				data = []byte("{")
			}
			must(t, os.WriteFile(path, data, 0600))
			f.reopen(t)
			_, e := f.Run(req)
			denied(t, e)
			f.execute(t, f.independent(t, "other"), 0)
		})
	}
}
func TestRegistrationRepair(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"missing", "truncated", "different", "runOnly", "newline", "emptyObject"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t, "v86", "merge", nil)
			a := f.independent(t, "first")
			b := f.independent(t, "second")
			original := f.execute(t, a, 0)
			ledger := filepath.Join(f.runs, "RECEIPTS.jsonl")
			before := read(t, ledger)
			p := filepath.Join(f.work, "requests", a.RequestID+".json")
			raw := read(t, p)
			switch mode {
			case "newline", "emptyObject":
				damaged := append(raw, '\n')
				if mode == "emptyObject" {
					damaged = []byte("{}")
				}
				must(t, os.WriteFile(p, damaged, 0600))
				must(t, os.Remove(filepath.Join(f.work, Binding{Authorization: a.Authorization, RequestID: a.RequestID}.use())))
				f.reopen(t)
				a.RequestID = "extra"
				_, err := f.Run(a)
				if err == nil || !bytes.Equal(before, read(t, ledger)) {
					t.Errorf("spent authorization reused after %s, err=%v", mode, err)
				}
				f.execute(t, b, 0)
				return
			case "missing":
				must(t, os.Remove(p))
			case "truncated", "runOnly":
				must(t, os.WriteFile(p, []byte("{"), 0600))
				if mode == "runOnly" {
					must(t, os.Remove(filepath.Join(f.work, Binding{Authorization: a.Authorization, RequestID: a.RequestID}.use())))
				}
			case "different":
				x, e := readJSON[Binding](f.Dispatcher.work, "requests/"+a.RequestID+".json")
				must(t, e)
				x.Authorization = b.Authorization
				x.Proposal = b.Proposal
				save(t, p, x)
			}
			f.reopen(t)
			b.RequestID = a.RequestID
			_, err := f.Run(b)
			if err == nil || !bytes.Equal(before, read(t, ledger)) {
				t.Error("lost request rebound or executed")
			}
			got, err := f.Run(a)
			if mode == "different" {
				if err == nil {
					t.Fatal("contradiction not blocked")
				}
				return
			}
			if err != nil || *got != *original || !bytes.Equal(raw, read(t, p)) {
				t.Fatalf("original binding not restored: %v", err)
			}
			a.RequestID = "extra"
			_, err = f.Run(a)
			denied(t, err)
			if !bytes.Equal(before, read(t, ledger)) {
				t.Fatal("consumed quota again")
			}
		})
	}
}
