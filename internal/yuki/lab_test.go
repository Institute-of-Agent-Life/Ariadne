package yuki

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/yuki/yukitest"
)

const synthetic = "synthetic-token-7f3a"
const scripts = "../../examples/p04-agents/yuki"

var archive struct{ runs, run string }

func TestMain(m *testing.M) {
	os.Setenv("YUKI_TEST_TOKEN", synthetic)
	if os.Getenv("YUKI_TEST_CHILD") != "" {
		child()
		return
	}
	os.Exit(func() int {
		dir, e := os.MkdirTemp("", "yuki-archive-")
		if e != nil {
			panic(e)
		}
		defer os.RemoveAll(dir)
		if e = os.CopyFS(dir+"/src", os.DirFS("../../examples/p02-three-maps")); e != nil {
			panic(e)
		}
		line, code, e := baseline.Run(dir+"/src/t01/base.manifest.json", dir+"/runs")
		if e != nil || code != 0 {
			panic(fmt.Sprint(line, e))
		}
		archive.runs, archive.run = dir+"/runs", strings.Fields(line)[1]
		return m.Run()
	}())
}

func must(t testing.TB, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

// errPaused stops a follower between two readings.
var errPaused = errors.New("paused by the test")

var resource = policy.Object{Study: "t01", Synthetic: jobs.Synthetic}

func openCatalog() (*egress.Catalog, error) {
	return egress.Open(archive.runs, archive.run, egress.Fields{Key: "comment_id", Account: "account", Text: "text", Label: "label", Relations: []string{"unit", "product", "month"}})
}

var sharedCatalog = sync.OnceValues(openCatalog)

func openStore(dir string) (*jobs.Store, error) {
	root, e := os.OpenRoot(dir)
	if e != nil {
		return nil, e
	}
	s := &jobs.Store{Root: root}
	policy.Attach(s, func(*jobs.Job) (policy.Object, error) { return resource, nil })
	return s, nil
}

type lab struct {
	*Runner
	t       testing.TB
	dir     string
	channel Channel
	policy  policy.Policy
	request Request
}

func channelTo(url string) Channel {
	return Channel{Origin: url, Entry: "synthetic-entry", DeviceID: "device-1", InstanceID: "instance-1", TokenEnv: "YUKI_TEST_TOKEN", Timeout: 5 * time.Second}
}

var identityOne = Me{"person-1", "requester-1", "synthetic-entry", "chat-1"}

// newLab prepares a real workspace whose policy grants one delegation channel.
func newLab(t testing.TB, url, level string) *lab {
	t.Helper()
	dir := t.TempDir()
	s, e := openStore(dir)
	must(t, e)
	t.Cleanup(func() { s.Root.Close() })
	catalog, e := sharedCatalog()
	must(t, e)
	l := &lab{t: t, dir: dir, channel: channelTo(url)}
	c, e := Open(l.channel)
	must(t, e)
	l.Runner = New(s, c, catalog)
	l.Pause = func(context.Context, time.Duration) error { return errPaused }
	x := c.executor(identityOne)
	must(t, policy.ConfirmExecutor(s, x, true))
	fp := x.Fingerprint()
	l.policy = policy.Policy{Study: "t01", Synthetic: jobs.Synthetic, Channels: map[string]policy.Channel{"yuki": {Fingerprint: fp, Autonomy: "explore", Egress: level}},
		Grants: []policy.Grant{{ID: "delegate", Fingerprint: fp, Action: "yuki_delegate", Object: resource, ExpiresAt: time.Now().Add(time.Hour)}}}
	must(t, policy.Publish(s, l.policy, true, 0))
	must(t, budget.Publish(s, budget.Config{Prices: map[string]int64{"yuki/yuki_delegate": 3}}, true, 0))
	must(t, s.Locked(func() error {
		return s.Task(jobs.Task{ID: "task", Study: "t01", Synthetic: jobs.Synthetic, Channel: "yuki", By: "researcher"})
	}))
	l.request = Request{ID: "delegate-1", TaskID: "task", StepKey: "step", OriginStep: "origin", GrantIDs: []string{"delegate"}, InputVersion: "v1",
		Access: egress.Access{Recipient: fp, Study: "t01", Synthetic: jobs.Synthetic, Channel: "yuki", Level: "summary", PolicyVersion: 1}}
	return l
}
func (l *lab) say(text string) {
	l.t.Helper()
	id, e := egress.RecordInput(l.Store, "task", "researcher", text)
	must(l.t, e)
	l.request.References = []egress.Reference{{Kind: "input", TaskID: "task", ID: id}}
}
func (l *lab) revoke() {
	l.t.Helper()
	p, e := policy.Current(l.Store, refs.Study{ID: "t01", Synthetic: true})
	must(l.t, e)
	p.Grants = nil
	must(l.t, policy.Publish(l.Store, p, true, p.Version))
}
func (l *lab) job() *jobs.Job {
	l.t.Helper()
	j, e := l.Store.Get(jobs.ID(l.request.ID))
	must(l.t, e)
	return j
}
func (l *lab) state() State {
	l.t.Helper()
	x, e := Read(l.Store, jobs.ID(l.request.ID))
	must(l.t, e)
	return x
}
func (l *lab) reasons() string {
	if o := l.state().Observation; o != nil {
		return strings.Join(o.Reasons, " ")
	}
	return ""
}

// reopen builds a second process' view of the same workspace.
func (l *lab) reopen(ch Channel) *lab {
	l.t.Helper()
	s, e := openStore(l.dir)
	must(l.t, e)
	l.t.Cleanup(func() { s.Root.Close() })
	c, e := Open(ch)
	must(l.t, e)
	next := *l
	next.Runner = New(s, c, l.Catalog)
	next.Pause = l.Pause
	return &next
}

// sound checks that no file of the workspace holds the token.
func (l *lab) sound() {
	l.t.Helper()
	must(l.t, filepath.WalkDir(l.dir, func(name string, d fs.DirEntry, e error) error {
		if e != nil || d.IsDir() {
			return e
		}
		b, e := os.ReadFile(name)
		if e == nil && strings.Contains(string(b), synthetic) {
			l.t.Errorf("token stored in %s", filepath.Base(name))
		}
		return e
	}))
}

// playing binds a script to the job that the lab will create.
func playing(t *testing.T, name string) (*lab, *yukitest.Script, *yukitest.Player) {
	t.Helper()
	plain := yukitest.Load(t, scripts, name)
	operation, target, body := plain.Submitted(t)
	sent, e := json.Marshal([]string{body.Text})
	must(t, e)
	id := jobs.ID("delegate-1")
	swap := []string{body.RequestID, RequestID(id), body.Text, string(sent), plain.PayloadHash, yukitest.Hash(operation, target, string(sent), nil)}
	for _, x := range plain.Exchanges {
		if strings.HasSuffix(x.Path, "/cancel") {
			var c yukitest.Submission
			must(t, json.Unmarshal(x.Request, &c))
			swap = append(swap, c.RequestID, CancelID(id, "w1", 1, "enough"))
		}
	}
	script := yukitest.Load(t, scripts, name, swap...)
	player := yukitest.Play(t, script, synthetic)
	l := newLab(t, player.Main().URL, "summary")
	l.say(body.Text)
	l.request.Work = target
	l.Pause = func(context.Context, time.Duration) error {
		if left := player.Left(); left == 0 || name == "late_event" && left == 1 {
			return errPaused
		}
		return nil
	}
	return l, script, player
}

func serving(t *testing.T, level string) (*lab, *yukitest.Service) {
	t.Helper()
	svc := yukitest.Serve(t, synthetic, "synthetic-entry")
	l := newLab(t, svc.URL, level)
	l.say("合成核對")
	return l, svc
}

// originals lists the values that a summary must never carry.
func originals(t testing.TB) (keys, texts []string) {
	t.Helper()
	f, e := os.Open("../../examples/p02-three-maps/t01/data/comments.csv")
	must(t, e)
	defer f.Close()
	rows, e := csv.NewReader(f).ReadAll()
	must(t, e)
	for _, row := range rows[1:] {
		keys = append(keys, row[slices.Index(rows[0], "comment_id")])
		texts = append(texts, row[slices.Index(rows[0], "text")])
	}
	return keys, texts
}

func childCommand(l *lab, point string) *exec.Cmd {
	exe, e := os.Executable()
	must(l.t, e)
	cmd := exec.Command(exe)
	request, e := json.Marshal(l.request)
	must(l.t, e)
	cmd.Env = append(os.Environ(), "YUKI_TEST_CHILD="+point, "YUKI_TEST_DIR="+l.dir, "YUKI_TEST_URL="+l.channel.Origin,
		"YUKI_TEST_RUNS="+archive.runs, "YUKI_TEST_RUN="+archive.run, "YUKI_TEST_REQUEST="+string(request))
	return cmd
}

// child delegates the request of its parent and kills itself at one point.
func child() {
	fail := func(e error) {
		if e != nil && !errors.Is(e, errPaused) {
			fmt.Println("child:", e)
			os.Exit(1)
		}
	}
	archive.runs, archive.run = os.Getenv("YUKI_TEST_RUNS"), os.Getenv("YUKI_TEST_RUN")
	s, e := openStore(os.Getenv("YUKI_TEST_DIR"))
	fail(e)
	c, e := Open(channelTo(os.Getenv("YUKI_TEST_URL")))
	fail(e)
	catalog, e := openCatalog()
	fail(e)
	r := New(s, c, catalog)
	r.Pause = func(context.Context, time.Duration) error { return errPaused }
	r.fault = func(name string) {
		if name == os.Getenv("YUKI_TEST_CHILD") {
			p, _ := os.FindProcess(os.Getpid())
			p.Kill()
			select {}
		}
	}
	var q Request
	fail(json.Unmarshal([]byte(os.Getenv("YUKI_TEST_REQUEST")), &q))
	j, e := r.Delegate(context.Background(), q)
	fail(e)
	fmt.Println(j.ID)
}
