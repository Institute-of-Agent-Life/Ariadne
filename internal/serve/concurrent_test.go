package serve

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
)

func (f *experiment) command(args ...string) *exec.Cmd {
	args = append(args, "-runs", f.runs, "-workspace", f.work)
	return exec.Command(f.bin, append([]string{"branch"}, args...)...)
}
func (f *experiment) cli(t *testing.T, args ...string) []byte {
	t.Helper()
	c := f.command(args...)
	if args[0] == "authorize" {
		// Supply the test researcher's explicit confirmation on a real terminal.
		// exec replaces the helper, keeping stdout and stderr separate.
		const terminal = `import os,pty,sys
m,s=pty.openpty()
os.dup2(s,0)
os.set_inheritable(m,True)
os.write(m,(sys.argv[1]+"\n").encode())
os.execv(sys.argv[2],sys.argv[2:])`
		c = exec.Command("/usr/bin/python3", append([]string{"-I", "-c", terminal, confirmation}, c.Args...)...)
	}
	var log bytes.Buffer
	c.Stderr = &log
	out, e := c.Output()
	if e != nil {
		t.Fatalf("%s: %v %s", args, e, log.String())
	}
	return out
}

type contender struct {
	id      string
	http    bool
	code    int
	out     []byte
	message string
}

func validateRace(attempts []contender, added []branch.Refusal, proposal, auth string) error {
	wins := 0
	for _, a := range attempts {
		if a.http && a.code == 200 || !a.http && a.code == 0 {
			var r branch.Result
			if json.Unmarshal(a.out, &r) != nil || r.Status != "succeeded" || r.Run == "" || r.RunSHA256 == "" {
				return fmt.Errorf("%s: invalid result", a.id)
			}
			wins++
			continue
		}
		if a.http && (a.code != 403 && a.code != 409) || !a.http && a.code != 2 {
			return fmt.Errorf("%s: unexpected code %d", a.id, a.code)
		}
		matches := 0
		for _, r := range added {
			if r.RequestID == a.id && r.Proposal == proposal && reflect.DeepEqual(r.AuthorizationsChecked, []string{auth}) && r.Reason == branch.ErrUnauthorized.Error() && a.message == r.Reason {
				matches++
			}
		}
		if matches != 1 {
			return fmt.Errorf("%s: expected one matching quota refusal, got %d", a.id, matches)
		}
	}
	if wins != 1 || len(added) != 2 {
		return fmt.Errorf("wins=%d refusals=%d", wins, len(added))
	}
	return nil
}
func (f *experiment) race(t *testing.T, s *service, p, auth string, typo bool) {
	t.Helper()
	refusals := filepath.Join(f.work, "refusals.jsonl")
	before := contents(t, refusals)
	counts := func() [3]int {
		files, e := os.ReadDir(f.runs)
		must(t, e)
		n := 0
		for _, d := range files {
			if d.IsDir() && !strings.HasPrefix(d.Name(), ".") {
				n++
			}
		}
		return [3]int{n, bytes.Count(contents(t, filepath.Join(f.runs, "RECEIPTS.jsonl")), []byte(`"type":"run"`)), f.count(t, "authorizations/"+auth+"/uses/0/[a-zA-Z0-9]*.json")}
	}
	prev := counts()
	prefix := "race-"
	if typo {
		prefix = "invalid-"
	}
	attempts := []contender{{id: prefix + "cli1"}, {id: prefix + "cli2"}, {id: prefix + "http", http: true}}
	s.check(t, "proposals/"+p, nil, 200)
	ready, gate, done := make(chan struct{}, 3), make(chan struct{}), make(chan struct{}, 3)
	for i := range attempts {
		a := &attempts[i]
		flag := "-request-id"
		if typo && i == 0 {
			flag = "-request-idd"
		}
		cmd := f.command("run", "-proposal", p, "-authorization", auth, flag, a.id, "-by", "tester")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		data := raw(t, object{"request_id": a.id, "authorization": auth, "requested_by": "tester"})
		go func() {
			defer func() { done <- struct{}{} }()
			ready <- struct{}{}
			<-gate
			if !a.http {
				a.out, _ = cmd.Output()
				a.code = cmd.ProcessState.ExitCode()
				a.message = strings.TrimSpace(stderr.String())
				return
			}
			r, e := s.send("proposals/"+p+"/runs", data, false)
			if e != nil {
				a.message = e.Error()
				return
			}
			defer r.Body.Close()
			a.code = r.StatusCode
			a.out, e = io.ReadAll(r.Body)
			if e != nil {
				a.code = -1
				return
			}
			var problem struct{ Error problem }
			if json.Unmarshal(a.out, &problem) == nil {
				a.message = problem.Error.Message
			}
		}()
	}
	for range 3 {
		<-ready
	}
	close(gate)
	for range 3 {
		<-done
	}
	after := counts()
	t.Logf("runs, receipts, reservations %v -> %v", prev, after)
	for i := range prev {
		if after[i] != prev[i]+1 {
			t.Fatal("wrong publication count")
		}
	}
	var added []branch.Refusal
	for b := range bytes.Lines(contents(t, refusals)[len(before):]) {
		t.Logf("refusal %s", bytes.TrimSpace(b))
		added = append(added, unpack[branch.Refusal](t, b))
	}
	for _, a := range attempts {
		t.Logf("%s code=%d message=%.80s result=%s", a.id, a.code, a.message, a.out)
	}
	err := validateRace(attempts, added, p, auth)
	if typo {
		if err == nil || !strings.Contains(err.Error(), "invalid-cli1: expected one matching quota refusal") || !strings.Contains(attempts[0].message, "request-idd") {
			t.Fatalf("bad flag escaped validator: %v", err)
		}
		t.Log(err)
		return
	}
	must(t, err)
}

// Include all files, including filesystem metadata, in the read-only check.
func treeDigest(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, root := range roots {
		must(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			i, err := entry.Info()
			if err != nil {
				return err
			}
			files[path] = i.ModTime().String()
			if i.Mode().IsRegular() {
				files[path] += fmt.Sprintf(" %x", sha256.Sum256(contents(t, path)))
			}
			return nil
		}))
	}
	return files
}

func TestCLIAndServe(t *testing.T) {
	t.Parallel()
	// Use two remaining keys for the independent CLI read-back fixture.
	f := newExperiment(t, func(src string) {
		path := filepath.Join(src, "base.manifest.json")
		m := unpack[object](t, contents(t, path))
		pipeline := m["steps"].([]any)[0].(object)["pipeline"].([]any)
		for _, k := range strings.Fields(string(contents(t, filepath.Join(src, "reference/base/sample.csv"))))[3:] {
			pipeline[0] = append(pipeline[0].([]any), "--restore", k)
		}
		must(t, os.WriteFile(path, raw(t, m), 0600))
	})
	f.build(t)
	input := filepath.Join(t.TempDir(), "input.json")
	must(t, os.WriteFile(input, raw(t, f.batch()), 0600))
	p := unpack[branch.Proposal](t, f.cli(t, "propose", "-in", input))
	f.cli(t, "preview", "-proposal", p.ID)
	grant := func() string {
		return unpack[branch.Authorization](t, f.cli(t, "authorize", "-proposal", p.ID, "-preview", "1", "-by", "tester")).ID
	}
	auth := grant()
	run := unpack[branch.Result](t, f.cli(t, "run", "-proposal", p.ID, "-authorization", auth, "-request-id", "shared"))
	cmd := f.command("run", "-proposal", p.ID, "-authorization", auth, "-request-id", "denied")
	b, e := cmd.CombinedOutput()
	if e == nil || cmd.ProcessState.ExitCode() != 2 || strings.TrimSpace(string(b)) != branch.ErrUnauthorized.Error() {
		t.Fatal(e, string(b))
	}
	sw := unpack[branch.Sweep](t, f.cli(t, "sweep", "create", "-base", f.base, "-lever", "restore", "-each", "unit"))
	sa := unpack[branch.Authorization](t, f.cli(t, "authorize", "-sweep", sw.ID, "-by", "tester"))
	summary := unpack[branch.Summary](t, f.cli(t, "sweep", "run", "-sweep", sw.ID, "-authorization", sa.ID, "-request-id", "scan"))
	if len(summary.Rows) != 2 || summary.Status != "complete" {
		t.Fatal(summary.Status)
	}
	if log := contents(t, filepath.Join(f.work, "sessions", "t01@synthetic", "activity.jsonl")); !bytes.Contains(log, []byte(`"surface":"command"`)) {
		t.Fatal("the summary was printed and not written down")
	}
	s := f.start(t)
	read := func(path string) []byte {
		t.Helper()
		before := treeDigest(t, f.work, f.runs)
		a := s.check(t, path, nil, 200)
		again := s.check(t, path, nil, 200)
		if !bytes.Equal(a, again) || !reflect.DeepEqual(before, treeDigest(t, f.work, f.runs)) {
			t.Fatalf("GET %s wrote or changed", path)
		}
		return a
	}
	if v := unpack[branch.LeverState](t, read("runs/"+f.base+"/levers")); v.Current["dedupe"] != "text" || len(v.Current["restore"].([]any)) != 46 {
		t.Fatal(v.Current)
	}
	state := unpack[branch.ProposalState](t, read("proposals/"+p.ID))
	if !reflect.DeepEqual(state.Proposal, p) || !reflect.DeepEqual(state.Previews, []int{1}) || len(state.Authorizations) != 1 {
		t.Fatal(state)
	}
	a := state.Authorizations[0]
	if a.ID != auth || a.Version != 1 || a.Limit != 1 || a.Used != 1 || len(a.Runs) != 1 || !reflect.DeepEqual(a.Runs[0].Result, &run) {
		t.Fatal(a)
	}
	if v := unpack[struct{ Proposals []branch.ProposalState }](t, read("proposals")); len(v.Proposals) != 3 {
		t.Fatal(len(v.Proposals))
	}
	if v := unpack[struct{ Refusals []branch.Refusal }](t, read("refusals")); len(v.Refusals) != 1 || v.Refusals[0].RequestID != "denied" || v.Refusals[0].Reason != branch.ErrUnauthorized.Error() {
		t.Fatal(v)
	}
	s.check(t, "sweeps/"+sw.ID, nil, 200) // the first look is written down
	if v := unpack[branch.SweepState](t, read("sweeps/"+sw.ID)); !reflect.DeepEqual(v.Sweep, &sw) || !reflect.DeepEqual(v.Summary, &summary) {
		t.Fatal("GET changed summary")
	}
	if v := unpack[branch.Result](t, s.check(t, "proposals/"+p.ID+"/runs", object{"request_id": "shared", "authorization": auth}, 200)); v != run {
		t.Fatal(v)
	}
	t.Run("threeWriters", func(t *testing.T) { f.race(t, s, p.ID, grant(), false) })
	t.Run("badFlag", func(t *testing.T) { f.race(t, s, p.ID, grant(), true) })
}
