package assist

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const secretName, secretValue = "ARIADNE_TEST_TOKEN", "synthetic-credential-7Q2x"

// study is one archived run shared by all tests. Nothing writes to it later.
var study struct {
	source, runs, run, sha, home, agent string
	catalog                             *egress.Catalog
}

func TestMain(m *testing.M) {
	if os.Getenv("ASSIST_CRASH") != "" {
		crashChild()
		return
	}
	dir, e := os.MkdirTemp("", "assist-")
	if e == nil {
		e = shared(dir)
	}
	code := 1
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
	} else {
		before, files := contentsOf(dir)
		code = m.Run()
		// The tests share one study and one archived run. None may change them.
		if after, n := contentsOf(dir); after != before || files < 20 || n != files {
			fmt.Fprintln(os.Stderr, "a test changed the shared samples", files, n)
			code = 1
		}
	}
	if e = os.RemoveAll(dir); e != nil {
		fmt.Fprintln(os.Stderr, e)
		code = 1
	}
	os.Exit(code)
}

func contentsOf(dir string) (string, int) {
	h, n := sha256.New(), 0
	for _, sub := range []string{"src", "runs", "agents"} {
		filepath.WalkDir(dir+"/"+sub, func(name string, d fs.DirEntry, e error) error {
			raw, err := os.ReadFile(name)
			if !d.IsDir() {
				fmt.Fprintln(h, name, len(raw), e, err)
				h.Write(raw)
				n++
			}
			return nil
		})
	}
	return fmt.Sprintf("%x", h.Sum(nil)), n
}

func shared(dir string) error {
	study.home = dir + "/home"
	study.runs = dir + "/runs"
	study.source = dir + "/src/t01"
	study.agent = dir + "/agents/assist/fake_assist.py"
	if e := errors.Join(
		os.CopyFS(dir+"/src", os.DirFS("../../examples/p02-three-maps")),
		os.CopyFS(dir+"/agents/assist", os.DirFS("../../examples/p04-agents/assist")),
		os.MkdirAll(study.home+"/settings", 0700),
		os.WriteFile(study.home+"/private.txt", []byte("synthetic home file"), 0600),
		os.WriteFile(study.home+"/settings/tool.json", []byte("{}"), 0600),
		os.Setenv("HOME", study.home),
		os.Setenv(secretName, secretValue),
	); e != nil {
		return e
	}
	line, status, e := baseline.Run(study.source+"/base.manifest.json", study.runs)
	if e != nil || status != 0 {
		return fmt.Errorf("baseline: %s %w", line, e)
	}
	study.run = strings.Fields(line)[1]
	return openStudy()
}

func openStudy() error {
	v, e := baseline.OpenVerified(study.runs + "/" + study.run)
	if e != nil {
		return e
	}
	study.sha = v.RunSHA256()
	v.Close()
	study.catalog, e = egress.Open(study.runs, study.run, egress.Fields{Key: "comment_id", Account: "account", Text: "text", Label: "label", Relations: []string{"unit", "product", "month"}})
	return e
}

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

type fixture struct {
	*testing.T
	r       *Runner
	s       *jobs.Store
	ws      string
	tools   string // outside every protected folder
	binding jobs.Binding
	first   jobs.Binding // untouched by any round
	round   int
	kept    int // files of changes that earlier rounds were allowed to store
	access  egress.Access
	fp      string
}

func object() policy.Object {
	return policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: study.sha, WallSeconds: 60}
}

func attached(root *os.Root) *jobs.Store {
	s := &jobs.Store{Root: root, Gated: true}
	policy.Attach(s, func(*jobs.Job) (policy.Object, error) { return object(), nil })
	return s
}

func newRunner(s *jobs.Store) *Runner {
	return &Runner{Store: s, Catalog: study.catalog, Runs: study.runs, Run: study.run,
		Channel: Channel{Adapter: "fake", Model: "synthetic", Credential: secretName, Limit: 40 * time.Second, Grace: 300 * time.Millisecond}}
}

// setup makes a workspace whose assistant is a shell script with this body.
// The body runs in the copy. $T is a folder that the sandbox lets it write to.
func setup(t *testing.T, body string) *fixture {
	t.Helper()
	f := &fixture{T: t, ws: t.TempDir(), tools: t.TempDir()}
	root, e := os.OpenRoot(f.ws)
	must(t, e)
	t.Cleanup(func() { root.Close() })
	t.Cleanup(f.reap)
	f.s = attached(root)
	f.r = newRunner(f.s)
	tool := f.tools + "/tool"
	script := fmt.Sprintf("#!/bin/sh\nT='%s'\necho run >>\"$T/launches\"\necho $$ >>\"$T/pids\"\nagent() { /usr/bin/python3 -I '%s' \"$1\" \"$PWD\"; }\n. \"$T/body\"\n", f.tools, study.agent)
	must(t, os.WriteFile(tool, []byte(script), 0700))
	must(t, os.WriteFile(f.tools+"/body", []byte(body+"\n"), 0600))
	who, e := f.r.Identify(policy.Tool{Name: "fake", Version: "1", Path: tool}, policy.Model{Vendor: "synthetic", Name: "synthetic", Version: "1"}, policy.Model{Vendor: "synthetic", Name: "synthetic", Version: "1"})
	must(t, e)
	must(t, policy.ConfirmExecutor(f.s, who.Executor, true))
	f.fp = who.Fingerprint
	f.publish(true)
	must(t, budget.Publish(f.s, budget.Config{Prices: map[string]int64{"fake/assist_code": 5}}, true, 0))
	must(t, f.s.Locked(func() error {
		return f.s.Task(jobs.Task{ID: "task", Study: "t01", Synthetic: jobs.Synthetic, Channel: "fake", By: "synthetic"})
	}))
	f.access = egress.Access{Recipient: f.fp, Study: "t01", Synthetic: jobs.Synthetic, Channel: "fake", Level: "summary", PolicyVersion: 1}
	f.binding = f.stage("request")
	return f
}

// publish writes the next policy version, with or without the grant.
func (f *fixture) publish(granted bool) {
	f.Helper()
	p, e := policy.Current(f.s, refs.Study{ID: "t01", Synthetic: true})
	must(f.T, e)
	p.Study, p.Synthetic = "t01", jobs.Synthetic
	p.Channels = map[string]policy.Channel{"fake": {Fingerprint: f.fp, Autonomy: "explore", Egress: "summary"}}
	p.Grants = nil
	if granted {
		p.Grants = []policy.Grant{{ID: "edit", Fingerprint: f.fp, Action: "assist_code", Object: object(), ExpiresAt: time.Now().Add(time.Hour)}}
	}
	must(f.T, policy.Publish(f.s, p, true, p.Version))
}

func (f *fixture) stage(request string) jobs.Binding {
	f.Helper()
	in, e := egress.RecordInput(f.s, "task", "synthetic", "請修改腳本")
	must(f.T, e)
	files, text, e := f.r.Prepare(request, f.access, "seed", []egress.Reference{{Kind: "input", TaskID: "task", ID: in}})
	must(f.T, e)
	return jobs.Binding{Kind: "assist", RequestID: request, TaskID: "task", StepKey: request, OriginStep: "origin", Executor: f.fp, GrantIDs: []string{"edit"}, PolicyVersion: 1, CopySHA256: files, InstructionSHA256: text}
}

// next prepares another job in the same workspace. The disclosure check of an
// identical copy is slow, so the checked delivery is repeated under a new id.
func (f *fixture) next(t *testing.T) {
	t.Helper()
	f.T = t
	t.Cleanup(f.reap)
	for _, name := range []string{"launches", "pids"} {
		os.Remove(f.tools + "/" + name)
	}
	f.kept = len(f.changeFiles())
	f.round++
	if f.round == 1 {
		f.first = f.binding
	}
	f.binding, f.r = f.first, newRunner(f.s)
	f.s.Fault = nil
	old, request := f.first.RequestID, fmt.Sprint("round-", f.round)
	for _, id := range []func(string) string{copyID, textID} {
		must(t, f.s.Root.Mkdir("egress/"+id(request), 0700))
		for _, name := range []string{"egress/requests/%s.json", "egress/%s/content.json", "egress/%s.json"} {
			raw, e := f.s.Root.ReadFile(fmt.Sprintf(name, id(old)))
			must(t, e)
			raw = []byte(strings.ReplaceAll(string(raw), id(old), id(request)))
			must(t, f.s.Root.WriteFile(fmt.Sprintf(name, id(request)), raw, 0600))
		}
	}
	f.binding.RequestID, f.binding.StepKey, f.binding.OriginStep = request, request, request
}

// rounds splits named cases into groups that run side by side.
func rounds(t *testing.T, names []string, run func(*fixture, string)) {
	slices.Sort(names)
	groups := min(4, (len(names)+3)/4)
	for n := range groups {
		t.Run(fmt.Sprint("group", n), func(t *testing.T) {
			t.Parallel()
			f := setup(t, "true")
			for i := n; i < len(names); i += groups {
				t.Run(names[i], func(t *testing.T) {
					f.next(t)
					run(f, names[i])
				})
			}
		})
	}
}

func (f *fixture) body(text string) {
	f.Helper()
	must(f.T, os.WriteFile(f.tools+"/body", []byte(text+"\n"), 0600))
}

// unheld waits until no process holds a lock file. One that stays held fails the test.
func (f *fixture) unheld(name string) {
	f.Helper()
	l, e := f.s.Root.OpenFile(name, os.O_RDWR, 0)
	if errors.Is(e, os.ErrNotExist) {
		return
	}
	must(f.T, e)
	defer l.Close()
	for end := time.Now().Add(20 * time.Second); syscall.Flock(int(l.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			f.Fatal("still held: ", name)
		}
	}
	must(f.T, syscall.Flock(int(l.Fd()), syscall.LOCK_UN))
}

func (f *fixture) job() *jobs.Job {
	f.Helper()
	j, e := f.s.Get(jobs.ID(f.binding.RequestID))
	must(f.T, e)
	return j
}

// start runs the delegation and returns the closed job with its result.
func (f *fixture) start() (*jobs.Job, Result) {
	f.Helper()
	j, e := f.r.Start(f.binding)
	must(f.T, e)
	return j, f.result()
}

func (f *fixture) result() Result {
	f.Helper()
	var r Result
	raw, e := f.s.Root.ReadFile(resultFile(jobs.ID(f.binding.RequestID)))
	must(f.T, e)
	must(f.T, json.Unmarshal(raw, &r))
	return r
}

func (f *fixture) lines(name string) []string {
	raw, e := os.ReadFile(f.tools + "/" + name)
	if e != nil {
		return nil
	}
	return strings.Fields(string(raw))
}

func (f *fixture) changeFiles() []string {
	f.Helper()
	var names []string
	e := fs.WalkDir(f.s.Root.FS(), changeDir, func(p string, d fs.DirEntry, e error) error {
		if e == nil && !d.IsDir() && !strings.HasPrefix(d.Name(), "._") {
			names = append(names, p)
		}
		return e
	})
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		f.Fatal(e)
	}
	return names
}

func (r Result) codes() []string {
	var out []string
	for _, x := range r.Reasons {
		out = append(out, x.Code)
	}
	return out
}

func (f *fixture) refused(j *jobs.Job, r Result, want string) {
	f.Helper()
	if j.Exec != "exited" || j.Outcome != "failed" || j.Receipt.Reason != "change_refused" || r.CodeChange != "" || !slices.Contains(r.codes(), want) {
		f.Fatalf("%s/%s %+v", j.Exec, j.Outcome, r)
	}
	if left := f.changeFiles(); len(left) != f.kept {
		f.Fatal("part of a refused change was stored", left)
	}
}

// finished fails when a process of this fixture is still running.
func (f *fixture) finished() {
	f.Helper()
	for _, pid := range f.lines("pids") {
		out, _ := exec.Command("ps", "-o", "pid=,stat=", "-g", pid).Output()
		for line := range strings.Lines(string(out)) {
			if !strings.Contains(line, "Z") {
				f.Error("process left behind", line)
			}
		}
	}
}

// reap stops assistants that a failed test left running. A group is signalled
// only while one of its members still runs this fixture's script.
func (f *fixture) reap() {
	for _, pid := range f.lines("pids") {
		out, _ := exec.Command("ps", "-o", "command=", "-g", pid).Output()
		var n int
		if fmt.Sscan(pid, &n); n > 1 && strings.Contains(string(out), f.tools+"/tool") {
			syscall.Kill(-n, syscall.SIGKILL)
		}
	}
}

// sweep kills the one process whose id a script wrote to this file.
func (f *fixture) sweep(name string) {
	for _, pid := range f.lines(name) {
		var n int
		if fmt.Sscan(pid, &n); n > 1 {
			syscall.Kill(n, syscall.SIGKILL)
		}
	}
}

func readAll(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	must(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if e != nil || !d.Type().IsRegular() {
			return e
		}
		raw, e := os.ReadFile(p)
		files[strings.TrimPrefix(p, dir+"/")] = string(raw)
		return e
	}))
	return files
}

// scripts reads the digests of the registered scripts from the study itself.
func scripts(into map[string]string) error {
	for _, name := range []string{"scripts/clean.py", "scripts/estimate.R", "scripts/pipeline.py"} {
		raw, e := os.ReadFile(study.source + "/" + name)
		if e != nil {
			return e
		}
		into[name] = digest(raw)
	}
	return nil
}
