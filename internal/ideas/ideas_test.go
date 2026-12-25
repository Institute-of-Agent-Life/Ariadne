package ideas

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline/baselinetest"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/yuki"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/yuki/yukitest"
)

const synthetic = "synthetic-token-51c8"

var catalog *egress.Catalog
var fields = egress.Fields{Key: "comment_id", Account: "account", Text: "text", Label: "label", Relations: []string{"unit", "product", "month"}}

func TestMain(m *testing.M) {
	os.Setenv("IDEAS_TEST_TOKEN", synthetic)
	os.Exit(func() int {
		// A child reuses the archive of its parent, which also removes it.
		runs, run := os.Getenv("IDEAS_TEST_RUNS"), os.Getenv("IDEAS_TEST_RUN")
		if runs == "" {
			dir, e := os.MkdirTemp("", "ideas-archive-")
			if e != nil {
				panic(e)
			}
			defer os.RemoveAll(dir)
			if e = os.CopyFS(dir+"/src", os.DirFS("../../examples/p02-three-maps")); e != nil {
				panic(e)
			}
			runs = dir + "/runs"
			line, code, e := baseline.Run(dir+"/src/t01/base.manifest.json", runs)
			if e != nil || code != 0 {
				panic(fmt.Sprint(line, e))
			}
			run = strings.Fields(line)[1]
			os.Setenv("IDEAS_TEST_RUNS", runs)
			os.Setenv("IDEAS_TEST_RUN", run)
		}
		var e error
		catalog, e = egress.Open(runs, run, fields)
		if e != nil {
			panic(e)
		}
		return m.Run()
	}())
}
func must(t testing.TB, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

type message = map[string]any

func say(id, text string) message {
	return message{"event_id": id, "direction": "inbound", "author": "person", "person_id": "requester-1", "binding_id": "elsewhere", "text": text, "attachments": []any{}}
}

// conversation serves the events after a cursor, as the real page does.
type conversation struct {
	*yukitest.Service
	mu     sync.Mutex
	events []message
	cap    int
	read   func(after string)
}

func (c *conversation) set(list ...message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = list
}
func converse(t testing.TB) *conversation {
	c := &conversation{Service: yukitest.Serve(t, synthetic, "synthetic-entry"), cap: yuki.PageSize}
	c.Handle = func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
		if r.Method != "GET" || r.URL.Path != "/client/v1/conversations/notes/events" {
			return false
		}
		after := r.URL.Query().Get("after")
		if c.read != nil {
			c.read(after)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		page := []message{}
		open := after == ""
		for _, ev := range c.events {
			if open && len(page) < c.cap {
				page = append(page, ev)
			}
			open = open || ev["event_id"] == after
		}
		yukitest.Reply(w, 200, message{"events": page, "source": "forged"})
		return true
	}
	return c
}

var resource = policy.Object{Study: "t01", Synthetic: jobs.Synthetic}

func openStore(t testing.TB, dir string) *jobs.Store {
	root, e := os.OpenRoot(dir)
	must(t, e)
	t.Cleanup(func() { root.Close() })
	s := &jobs.Store{Root: root}
	policy.Attach(s, func(*jobs.Job) (policy.Object, error) { return resource, nil })
	return s
}
func connector(t testing.TB, dir, url, conversation string, grant bool) *Connector {
	t.Helper()
	s := openStore(t, dir)
	c, e := yuki.Open(yuki.Channel{Origin: url, Entry: "synthetic-entry", DeviceID: "device-1", InstanceID: "instance-1", TokenEnv: "IDEAS_TEST_TOKEN", Timeout: 5 * time.Second})
	must(t, e)
	x, e := c.Connect(t.Context())
	must(t, e)
	fp := x.Executor.Fingerprint()
	if grant {
		must(t, policy.ConfirmExecutor(s, x.Executor, true))
		must(t, policy.Publish(s, policy.Policy{Study: "t01", Synthetic: jobs.Synthetic, Channels: map[string]policy.Channel{"yuki": {Fingerprint: fp, Autonomy: "explore", Egress: "summary"}},
			Grants: []policy.Grant{{ID: "read", Fingerprint: fp, Action: "yuki_delegate", Object: resource, ExpiresAt: time.Now().Add(time.Hour)}}}, true, 0))
	}
	return &Connector{Store: s, Client: c, Catalog: catalog, Conversation: conversation, Object: resource, GrantIDs: []string{"read"},
		Access: egress.Access{Recipient: fp, Study: "t01", Synthetic: jobs.Synthetic, Channel: "yuki", Level: "summary", PolicyVersion: 1},
		Known:  func(x Target) (bool, error) { return x.Branch == "base" && x.Node == "x" && x.Version == "1", nil }}
}
func files(t testing.TB, s *jobs.Store, skip string) map[string]string {
	t.Helper()
	out := map[string]string{}
	must(t, fs.WalkDir(s.Root.FS(), ".", func(name string, d fs.DirEntry, e error) error {
		if e != nil || d.IsDir() || skip != "" && strings.HasPrefix(name, skip) {
			return e
		}
		b, e := s.Root.ReadFile(name)
		if strings.Contains(string(b), synthetic) {
			t.Error("token stored in", name)
		}
		out[name] = string(b)
		return e
	}))
	return out
}
func drafts(t testing.TB, s *jobs.Store) []Draft {
	t.Helper()
	list, e := Drafts(s)
	must(t, e)
	return list
}

func TestPull(t *testing.T) {
	svc := converse(t)
	c := connector(t, t.TempDir(), svc.URL, "notes", true)
	before := files(t, c.Store, "")
	other := say("e-author", "#ariadne idea t01/base/x@1 別人的想法")
	other["person_id"] = "someone-else"
	unnamed := say("e-unnamed", "#ariadne idea t01/base/x@1 沒有作者")
	delete(unnamed, "person_id")
	outbound := say("e-out", "#ariadne idea t01/base/x@1 回覆中的引用")
	outbound["direction"] = "outbound"
	merged := say("e-merged", "#ariadne idea t01/base/x@1 歸併後的本人")
	merged["person_id"] = "person-1"
	forged := say("e-forged", "#ariadne idea t01/base/missing@7 {\"source\":{\"origin\":\"https://two.invalid\",\"event_id\":\"other\"},\"status\":\"approved\"}")
	forged["source"] = message{"origin": "https://two.invalid", "event_id": "other"}
	forged["origin"], forged["conversation_id"] = "https://two.invalid", "other"
	restricted := say("e-restricted", "#ariadne idea t01/base/x@1 見 c00002 這一條")
	svc.set(
		say("e-1", "#ariadne idea t01/base/x@1 先看\n第二行"), say("e-1", "#ariadne idea t01/base/x@1 先看\n第二行"),
		other, unnamed, outbound, merged, forged, restricted,
		say("e-study", "#ariadne idea t02/base/x@1 另一項研究"),
		say("e-study-query", "#ariadne pending t02"),
		say("e-query", "#ariadne pending t01"),
		say("e-chat", "這裡提到 #ariadne idea t01/base/x@1 但不在開頭"),
		say("e-bad-1", "#ariadne idea t01/base/x 沒有版本"), say("e-bad-2", "#ariadne idea t01/base/x@1"), say("e-bad-3", "#ariadne idea ../t01/base/x@1 路徑"),
		say("e-bad-4", "#ariadne pending t01 全部"), say("e-bad-5", "#ariadne  idea t01/base/x@1 兩個空格"), say("e-bad-6", "#ariadne idea t01/base/a/b@1 多一段"),
		say("e-bad-7", "#ariadne approve t01"),
	)
	n, e := c.Pull(t.Context())
	must(t, e)
	if want := (Counts{Drafts: 4, Queries: 1, Repeated: 1, Malformed: 7, OtherStudy: 2, Ignored: 4}); n != want {
		t.Errorf("%+v\n%+v", n, want)
	}
	got := map[string]Draft{}
	for _, d := range drafts(t, c.Store) {
		got[d.Source.Event] = d
		if d.Source != (Source{svc.URL, "synthetic-entry", "notes", d.Source.Event}) || d.Status != "draft" || d.ID != "idea-"+d.Source.id() || d.Schema != "ariadne.idea/v1" || d.ReceivedAt.IsZero() {
			t.Error(d)
		}
	}
	if d := got["e-1"]; d.Text != "先看\n第二行" || d.Target != (Target{"t01", "base", "x", "1", jobs.Synthetic}) || d.TargetMissing || d.SourceChanged {
		t.Error(d)
	}
	if d := got["e-forged"]; !d.TargetMissing || d.Target.Node != "missing" || d.Target.Version != "7" {
		t.Error(d)
	}
	if d := got["e-restricted"]; !d.Withheld || d.Text != "" {
		t.Error(d)
	}
	if got["e-merged"].Text == "" || len(got) != 4 {
		t.Error(got)
	}
	queries, e := Queries(c.Store)
	must(t, e)
	if len(queries) != 1 || queries[0].Study != "t01" || queries[0].Source.Event != "e-query" {
		t.Error(queries)
	}
	// Reading and showing only: no command, and nothing but ideas/ changed.
	if svc.Count("POST", "/") != 0 {
		t.Error("answered in the conversation")
	}
	after := files(t, c.Store, "ideas/")
	if len(after) != len(before) {
		t.Error("files outside ideas/ appeared")
	}
	for name, b := range before {
		if after[name] != b {
			t.Error("changed", name)
		}
	}
}

func TestRepeatedDelivery(t *testing.T) {
	svc := converse(t)
	dir := t.TempDir()
	c := connector(t, dir, svc.URL, "notes", true)
	svc.set(say("e-1", "#ariadne idea t01/base/x@1 初次"), say("e-2", "#ariadne pending t01"))
	_, e := c.Pull(t.Context())
	must(t, e)
	first := drafts(t, c.Store)[0]
	for i, text := range []string{"#ariadne idea t01/base/x@1 初次", "#ariadne idea t01/base/x@1 改過", "#ariadne pending t01", "#ariadne idea t01/base/x@1 初次"} {
		// Forget the cursor, so that the service delivers everything again.
		must(t, c.Store.Root.RemoveAll("ideas/cursors"))
		svc.set(say("e-1", text), say("e-2", "#ariadne pending t01"))
		n, e := connector(t, dir, svc.URL, "notes", false).Pull(t.Context())
		must(t, e)
		list := drafts(t, c.Store)
		want := first
		want.SourceChanged = i > 0
		if len(list) != 1 || list[0] != want || n.Repeated != 2 || n.Drafts+n.Queries != 0 {
			t.Error(i, list, n)
		}
	}
	// One page repeats an event with other content. Each copy is checked alone
	// and the first one decides.
	const open, shut, other = "#ariadne idea t01/base/x@1 初次", "#ariadne idea t01/base/x@1 見 c00002", "#ariadne idea t01/base/x@1 見 c00003"
	for i, x := range []struct {
		first, second     string
		withheld, changed bool
	}{{shut, open, true, true}, {open, shut, false, true}, {shut, other, true, true}, {shut, shut, true, false}} {
		c := connector(t, t.TempDir(), svc.URL, "notes", true)
		svc.set(say("e-1", x.first), say("e-1", x.second))
		_, e := c.Pull(t.Context())
		must(t, e)
		list := drafts(t, c.Store)
		if len(list) != 1 || list[0].Withheld != x.withheld || list[0].SourceChanged != x.changed || (list[0].Text == "") != x.withheld {
			t.Error(i, list)
		}
		for name, b := range files(t, c.Store, "") {
			if strings.Contains(b, "c0000") {
				t.Error("a withheld text was stored in", name)
			}
		}
	}
	// The same event id of another conversation is another source.
	if a, b := (Source{"o", "e", "c", "1"}), (Source{"o", "e", "c1", ""}); a.id() == b.id() {
		t.Error("sources collide")
	}
}

// The process dies after the drafts and before the cursor.
func TestInterruptedPage(t *testing.T) {
	if dir := os.Getenv("IDEAS_TEST_DIR"); dir != "" {
		c := connector(t, dir, os.Getenv("IDEAS_TEST_URL"), "notes", false)
		c.fault = func(at string) {
			if at == "stored" {
				p, _ := os.FindProcess(os.Getpid())
				p.Kill()
				time.Sleep(time.Minute)
			}
		}
		c.Pull(t.Context())
		t.Fatal("survived")
	}
	svc := converse(t)
	dir := t.TempDir()
	c := connector(t, dir, svc.URL, "notes", true)
	var list []message
	for i := range 2*yuki.PageSize + 5 {
		list = append(list, say(fmt.Sprintf("e-%03d", i), fmt.Sprintf("#ariadne idea t01/base/x@1 第 %d 個", i)))
	}
	svc.set(list...)
	exe, e := os.Executable()
	must(t, e)
	cmd := exec.Command(exe, "-test.run=^TestInterruptedPage$")
	cmd.Env = append(os.Environ(), "IDEAS_TEST_DIR="+dir, "IDEAS_TEST_URL="+svc.URL)
	if b, e := cmd.CombinedOutput(); e == nil || strings.Contains(string(b), "survived") {
		t.Fatal(string(b))
	}
	if n := len(drafts(t, c.Store)); n != yuki.PageSize {
		t.Fatal("drafts before the cursor", n)
	}
	if _, e = c.Store.Root.Stat("ideas/cursors"); e == nil {
		t.Fatal("the cursor went first")
	}
	var cursors []string
	svc.read = func(after string) { cursors = append(cursors, after) }
	n, e := c.Pull(t.Context())
	must(t, e)
	if n.Drafts != yuki.PageSize+5 || n.Repeated != yuki.PageSize || len(drafts(t, c.Store)) != len(list) {
		t.Fatalf("%+v %d", n, len(drafts(t, c.Store)))
	}
	if strings.Join(cursors, " ") != " e-049 e-099" {
		t.Fatal(cursors)
	}
	svc.set(append(list, say("e-new", "#ariadne idea t01/base/x@1 後來"))...)
	n, e = connector(t, dir, svc.URL, "notes", false).Pull(t.Context())
	must(t, e)
	if n.Drafts != yuki.PageSize+6 || cursors[3] != "e-104" {
		t.Fatalf("%+v %v", n, cursors)
	}
}

func TestRevokedPull(t *testing.T) {
	for _, when := range []string{"before", "identity", "during", "between"} {
		svc := converse(t)
		c := connector(t, t.TempDir(), svc.URL, "notes", true)
		var list []message
		for i := range yuki.PageSize + 1 {
			list = append(list, say(fmt.Sprint("e-", i), "#ariadne idea t01/base/x@1 一"))
		}
		svc.set(list...)
		revoke := func() {
			p, e := policy.Current(c.Store, refs.Study{ID: "t01", Synthetic: true})
			must(t, e)
			p.Grants = nil
			must(t, policy.Publish(c.Store, p, true, p.Version))
		}
		pages := 0
		switch when {
		case "before":
			revoke()
		case "identity":
			handle := svc.Handle
			svc.Handle = func(w http.ResponseWriter, r *http.Request, b []byte) bool {
				if r.URL.Path == "/client/v1/me" {
					revoke()
				}
				return handle(w, r, b)
			}
		case "during":
			svc.read = func(string) { pages++; revoke() }
		case "between":
			c.Known = func(Target) (bool, error) { return true, nil }
			c.fault = func(at string) {
				if at == "read" {
					if pages++; pages == 2 {
						revoke()
					}
				}
			}
		}
		calls := svc.Count("", "/")
		_, e := c.Pull(t.Context())
		if !errors.Is(e, policy.ErrDenied) {
			t.Error(when, e)
		}
		want := map[string]int{"between": yuki.PageSize}[when]
		if n := len(drafts(t, c.Store)); n != want {
			t.Error(when, "drafts", n)
		}
		var at cursor
		must(t, c.load("ideas/cursors/"+digest([]string{svc.URL, "synthetic-entry", "notes", "t01@synthetic"})+".json", &at))
		if at.After != map[string]string{"between": "e-49"}[when] {
			t.Error(when, "cursor", at.After)
		}
		if svc.Count("GET", "/client/v1/conversations/") != map[string]int{"during": 1, "between": 2}[when] || when == "before" && svc.Count("", "/") != calls {
			t.Error("read after the withdrawal")
		}
	}
}

// A real study can have the id of a synthetic one. A message names only the id,
// so the run that it points at decides, and each study has a grant and a cursor
// of its own.
func TestTwinStudies(t *testing.T) {
	svc := converse(t)
	c := connector(t, t.TempDir(), svc.URL, "notes", true)
	svc.set(say("e-1", "#ariadne idea t01/base/x@practice 練手"), say("e-2", "#ariadne idea t01/base/x@real 正式"), say("e-3", "#ariadne pending t01"))
	in := func(kind string) func(Target) (bool, error) {
		return func(x Target) (bool, error) {
			if x.Version != kind {
				return false, ErrOtherStudy
			}
			return true, nil
		}
	}
	c.Known = in("practice")
	n, e := c.Pull(t.Context())
	must(t, e)
	if want := (Counts{Drafts: 1, Queries: 1, OtherStudy: 1}); n != want {
		t.Errorf("%+v", n)
	}
	own := *c
	run, _ := baselinetest.Twin(t, os.Getenv("IDEAS_TEST_RUNS"))
	own.Catalog, e = egress.Open(os.Getenv("IDEAS_TEST_RUNS"), run, fields)
	must(t, e)
	own.Object.Synthetic, own.Access.Synthetic, own.Known = jobs.Real, jobs.Real, in("real")
	calls := svc.Count("", "/")
	if _, e = own.Pull(t.Context()); !errors.Is(e, policy.ErrDenied) || svc.Count("", "/") != calls {
		t.Fatal("read for the real study with the grant of the synthetic one", e)
	}
	p, e := policy.Current(c.Store, refs.Study{ID: "t01", Synthetic: true})
	must(t, e)
	p.Synthetic, p.Grants[0].Object.Synthetic = jobs.Real, jobs.Real
	must(t, policy.Publish(c.Store, p, true, 0))
	// The real study reads the first message after its author changed it. What the
	// synthetic one keeps stays as it is, also where that does not say its kind.
	kept := func() (name string, raw []byte) {
		for name, text := range files(t, c.Store, "") {
			if strings.HasPrefix(name, "ideas/idea-") && strings.Contains(text, "練手") {
				return name, []byte(text)
			}
		}
		t.Fatal("no draft")
		return "", nil
	}
	cursor := func(study refs.Study) string {
		return "ideas/cursors/" + digest([]string{c.Client.Origin(), c.Client.Entry(), "notes", study.Dir()}) + ".json"
	}
	svc.set(say("e-1", "#ariadne idea t01/base/x@practice 練手，改過"), say("e-2", "#ariadne idea t01/base/x@real 正式"), say("e-3", "#ariadne pending t01"))
	name, whole := kept()
	unsaid := bytes.Replace(whole, []byte(`,"synthetic":true`), nil, 1)
	if bytes.Equal(whole, unsaid) {
		t.Fatal(string(whole))
	}
	for i, was := range [][]byte{unsaid, whole} {
		must(t, c.Store.Root.WriteFile(name, was, 0600))
		n, e = own.Pull(t.Context())
		must(t, e)
		if want := (Counts{Drafts: 1 - i, Repeated: 2 + i}); n != want {
			t.Errorf("%+v", n)
		}
		if _, now := kept(); !bytes.Equal(now, was) {
			t.Error("another study changed it to", string(now))
		}
		must(t, c.Store.Root.Remove(cursor(refs.Study{ID: "t01"})))
	}
	// Its own study notices the change.
	for _, was := range [][]byte{unsaid, whole} {
		must(t, errors.Join(c.Store.Root.WriteFile(name, was, 0600), c.Store.Root.Remove(cursor(refs.Study{ID: "t01", Synthetic: true}))))
		_, e = c.Pull(t.Context())
		must(t, e)
		if _, now := kept(); !bytes.Contains(now, []byte(`"source_changed":true`)) {
			t.Error("not noticed", string(now))
		}
	}
	must(t, c.Store.Root.WriteFile(name, whole, 0600))
	asked, e := Queries(c.Store)
	if must(t, e); len(asked) != 1 || asked[0].Study != "t01" || asked[0].Synthetic != jobs.Synthetic {
		t.Errorf("%+v", asked)
	}
	got := map[string]jobs.StudyKind{}
	for _, d := range drafts(t, c.Store) {
		if got[d.Text] = d.Target.Synthetic; d.SourceChanged || d.TargetMissing {
			t.Error(d)
		}
	}
	if want := map[string]jobs.StudyKind{"練手": jobs.Synthetic, "正式": jobs.Real}; !maps.Equal(got, want) {
		t.Error(got)
	}
	// The grant is for the real study, but the terms of delivery are not.
	mixed := own
	mixed.Access.Synthetic = jobs.Synthetic
	calls = svc.Count("", "/")
	if _, e = mixed.Pull(t.Context()); !errors.Is(e, policy.ErrDenied) || svc.Count("", "/") != calls {
		t.Error("read under the terms of the synthetic study", e)
	}
	own.Object.Synthetic = jobs.Unsaid
	if _, e = own.Pull(t.Context()); !errors.Is(e, jobs.ErrUnverified) {
		t.Error("a study that does not say its kind", e)
	}
}

// The entry is bound to someone else after the first page.
func TestReboundPull(t *testing.T) {
	svc := converse(t)
	c := connector(t, t.TempDir(), svc.URL, "notes", true)
	var list []message
	for i := range yuki.PageSize + 1 {
		list = append(list, say(fmt.Sprint("e-", i), "#ariadne idea t01/base/x@1 一"))
	}
	svc.set(list...)
	handle, rebound := svc.Handle, false
	svc.Handle = func(w http.ResponseWriter, r *http.Request, b []byte) bool {
		if rebound && r.URL.Path == "/client/v1/me" {
			yukitest.Reply(w, 200, message{"person_id": "other", "request_person_id": "requester-1", "binding_id": "synthetic-entry", "conversation_id": "chat-1"})
			return true
		}
		return handle(w, r, b)
	}
	var pages []string
	svc.read = func(after string) { pages = append(pages, after); rebound = true }
	_, e := c.Pull(t.Context())
	if !errors.Is(e, policy.ErrDenied) || len(pages) != 1 || len(drafts(t, c.Store)) != yuki.PageSize {
		t.Fatal(e, pages, len(drafts(t, c.Store)))
	}
	var at cursor
	must(t, c.load("ideas/cursors/"+digest([]string{svc.URL, "synthetic-entry", "notes", "t01@synthetic"})+".json", &at))
	if at.After != "e-49" {
		t.Error("cursor", at.After)
	}
}

// Another identity behind the entry, a stalled page or a mistyped event stops
// the reading and leaves the cursor.
func TestRefusedPage(t *testing.T) {
	svc := converse(t)
	c := connector(t, t.TempDir(), svc.URL, "notes", true)
	good := say("e-1", "#ariadne idea t01/base/x@1 一")
	for name, bad := range map[string]message{
		"no id":       {"direction": "inbound", "text": "x", "person_id": "requester-1"},
		"typed text":  {"event_id": "e-2", "direction": "inbound", "text": 3, "person_id": "requester-1"},
		"typed id":    {"event_id": 2, "direction": "inbound", "text": "x"},
		"no path":     {"event_id": "e-2"},
		"token":       {"event_id": "e-2", "direction": "inbound", "text": synthetic},
		"typed owner": {"event_id": "e-2", "direction": "inbound", "text": "x", "person_id": 1},
	} {
		svc.set(good, bad)
		if _, e := c.Pull(t.Context()); !errors.Is(e, jobs.ErrUnverified) || len(drafts(t, c.Store)) != 0 {
			t.Error(name, e)
		}
	}
	svc.cap = 60
	var many []message
	for i := range 60 {
		many = append(many, say(fmt.Sprint("e-", i), "x"))
	}
	svc.set(many...)
	if _, e := c.Pull(t.Context()); !errors.Is(e, jobs.ErrUnverified) {
		t.Error("oversized page", e)
	}
	svc.set(good)
	_, e := c.Pull(t.Context())
	must(t, e)
	handle := svc.Handle
	svc.Handle = func(w http.ResponseWriter, r *http.Request, b []byte) bool {
		if strings.HasSuffix(r.URL.Path, "/events") {
			yukitest.Reply(w, 200, message{"events": []message{good}})
			return true
		}
		return handle(w, r, b)
	}
	if _, e = c.Pull(t.Context()); !errors.Is(e, jobs.ErrUnverified) {
		t.Error("stalled page", e)
	}
	svc.Handle = func(w http.ResponseWriter, r *http.Request, b []byte) bool {
		if r.URL.Path == "/client/v1/me" {
			yukitest.Reply(w, 200, message{"person_id": "other", "request_person_id": "requester-1", "binding_id": "synthetic-entry", "conversation_id": "chat-1"})
			return true
		}
		t.Error("read under another identity")
		return handle(w, r, b)
	}
	if _, e = c.Pull(t.Context()); !errors.Is(e, policy.ErrDenied) {
		t.Error("changed identity", e)
	}
	b, e := json.Marshal(drafts(t, c.Store))
	must(t, e)
	if strings.Contains(string(b), synthetic) {
		t.Error("token stored")
	}
}
