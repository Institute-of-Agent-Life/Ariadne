package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline/baselinetest"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const (
	focus  = "08-2025-05"
	record = "c00650"
	goal   = "核对产品月 08-2025-05 的规则。"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func encode(v any) []byte { b, _ := json.Marshal(v); return b }
func read(t *testing.T, name string) []byte {
	t.Helper()
	b, e := os.ReadFile(name)
	must(t, e)
	return b
}

// TestMain keeps one pristine archive for all tests of a process.
var archive struct {
	sync.Once
	dir, base string
}

func TestMain(m *testing.M) {
	code := m.Run()
	if archive.dir != "" {
		os.RemoveAll(archive.dir)
	}
	os.Exit(code)
}

type fixture struct {
	*Runner
	t                    *testing.T
	tmp, work, runs      string
	base, digest         string
	real                 bool // the study is not the synthetic one
	selection, selDigest string
	script               string
	mu                   sync.Mutex
	bodies               [][]byte
	// edit changes a reply on its way from the script.
	edit func(int, *model.Response)
	// cut makes the connection fail after the provider has the request.
	cut func(int) bool
}

func setup(t *testing.T) *fixture {
	t.Helper()
	tmp := t.TempDir()
	f := &fixture{t: t, tmp: tmp, work: tmp + "/work", runs: tmp + "/runs"}
	archive.Do(func() {
		dir, e := os.MkdirTemp("", "agent-archive-")
		must(t, e)
		archive.dir = dir
		must(t, os.CopyFS(dir+"/src", os.DirFS("../../examples/p02-three-maps")))
		line, code, e := baseline.Run(dir+"/src/t01/base.manifest.json", dir+"/runs")
		must(t, e)
		if code != 0 {
			t.Fatal(line)
		}
		archive.base = strings.Fields(line)[1]
	})
	f.base = archive.base
	must(t, os.CopyFS(f.runs, os.DirFS(archive.dir+"/runs")))
	must(t, os.CopyFS(tmp+"/agents", os.DirFS("../../examples/p04-agents")))
	must(t, os.Mkdir(f.work, 0700))
	v, e := baseline.OpenVerified(f.runs + "/" + f.base)
	must(t, e)
	f.digest = v.RunSHA256()
	v.Close()
	f.choose()
	f.open()
	t.Cleanup(func() { f.Close() })
	return f
}

// twin has the same workspace, and its study has the same id but is real.
func (f *fixture) twin() *fixture {
	t := f.t
	t.Helper()
	twin := &fixture{t: t, tmp: f.tmp, work: f.work, runs: f.runs, real: true}
	twin.base, twin.digest = baselinetest.Twin(t, f.runs)
	twin.choose()
	twin.open()
	t.Cleanup(func() { twin.Close() })
	return twin
}

// open starts the program again on the same workspace.
func (f *fixture) open() {
	f.t.Helper()
	if f.Runner != nil {
		f.Close()
	}
	var e error
	f.Runner, e = Open(f.runs, f.work)
	must(f.t, e)
	f.Provider = f.provider
}

func (f *fixture) choose() {
	t := f.t
	r := lineage.Open(f.runs + "/" + f.base)
	v, e := r.Record(record)
	must(t, e)
	req := hash([]byte(record))[:32]
	f.selection = "sel-" + hash([]byte(f.base + "\n" + req))[:32]
	item := map[string]any{"run": f.base, "record": record, "start": 0, "end": 1, "text": string([]rune(*v.Text)[:1]), "record_sha256": hash([]byte(*v.Text)), "unit": v.Unit, "state": "ok", "path_up": v.PathUp, "stop": v.Stop, "source": v.Source, "rule_version": v.Membership.RuleVersion, "label_version": v.Membership.LabelVersion}
	raw := encode(map[string]any{"schema": "ariadne.selection/v1", "id": f.selection, "context": lineage.Context{Study: "t01", Branch: r.Declaration.Branch.ID, Run: f.base, Map: "tree", Object: lineage.Object{Kind: "coefficient", ID: "x"}, Sample: []string{}}, "request_id": req, "items": []any{item}, "synthetic": !f.real, "question": r.Declaration.Study.Question, "note": "合成", "status": "ok", "created_at": time.Now().UTC()})
	f.selDigest = hash(raw)
	must(t, os.MkdirAll(f.work+"/selections/"+f.selection, 0700))
	must(t, os.WriteFile(f.work+"/selections/"+f.selection+"/selection.json", raw, 0600))
}

func (f *fixture) settings(id, script string) model.Settings {
	return model.Settings{ID: id, Provider: "fake", Model: policy.Model{Vendor: "synthetic", Name: "fixture-" + id, Version: "1"}, MaxTokens: 1000, Script: f.tmp + "/agents/" + script}
}
func (f *fixture) request(id, script string) Request {
	return Request{RequestID: id, Settings: f.settings("one", script), Study: "t01", Base: f.base, Fields: egress.Fields{Key: "comment_id", Account: "account", Text: "text", Label: "label", Relations: []string{"unit", "product", "month"}}, Selection: f.selection, Goal: goal, By: "tester", Limits: Limits{Turns: 12}}
}

var actions = []string{"model_call", "read_summary", "propose", "preview", "run_derived"}

// permit publishes a policy that gives each channel the listed actions.
func (f *fixture) permit(level string, list []string, channels ...model.Settings) {
	t := f.t
	t.Helper()
	study := refs.Study{ID: "t01", Synthetic: !f.real}
	old, e := policy.Current(f.s, study)
	must(t, e)
	next := policy.Policy{Study: study.ID, Synthetic: jobs.KindOf(study.Synthetic), Channels: map[string]policy.Channel{}}
	var scripts []string
	v, e := baseline.OpenVerified(f.runs + "/" + f.base)
	must(t, e)
	for _, x := range v.Manifest.Files {
		if x.Role == "script" {
			scripts = append(scripts, x.SHA256)
		}
	}
	v.Close()
	for _, s := range channels {
		x, e := f.executor(s)
		must(t, e)
		must(t, policy.ConfirmExecutor(f.s, x, true))
		fp := x.Fingerprint()
		next.Channels[s.ID] = policy.Channel{Fingerprint: fp, Autonomy: "trial", Egress: level}
		wide := policy.Object{Study: study.ID, Synthetic: jobs.KindOf(study.Synthetic), BaseRunSHA256: f.digest, Scopes: []string{"group", "batch"}, Scripts: scripts}
		chosen := wide
		chosen.Selection, chosen.SelectionSHA256 = f.selection, f.selDigest
		for _, a := range list {
			for name, o := range map[string]policy.Object{"chosen": chosen, "wide": wide} {
				next.Grants = append(next.Grants, policy.Grant{ID: s.ID + "-" + name + "-" + a, Fingerprint: fp, Action: a, Object: o, ExpiresAt: time.Now().Add(time.Hour)})
			}
		}
	}
	slices.SortFunc(next.Grants, func(a, b policy.Grant) int { return strings.Compare(a.ID, b.ID) })
	must(t, policy.Publish(f.s, next, true, old.Version))
	b, e := budget.Current(f.s)
	must(t, e)
	if b.Prices == nil {
		b.Prices = map[string]int64{}
	}
	for _, s := range channels {
		b.Prices[s.ID+"/model_call"] = 1000
	}
	must(t, budget.Publish(f.s, b, true, b.Version))
}

// trust writes a passed capability test. TestCapability earns it for real.
func (f *fixture) trust(channels ...model.Settings) {
	for _, s := range channels {
		x, e := f.executor(s)
		must(f.t, e)
		must(f.t, f.s.Locked(func() error {
			return saveAccess(f.s, Access{Schema: "ariadne.access/v1", Channel: s.ID, Study: "t01", Executor: x.Fingerprint(), SamplePassed: Item{Passed: true}})
		}))
	}
}

// start creates a task after the researcher has seen the visible copy.
func (f *fixture) start(q Request) string {
	f.t.Helper()
	shown, e := f.Preview(q)
	must(f.t, e)
	q.Copy = shown.SHA256
	id, e := f.Create(q)
	must(f.t, e)
	return id
}
func (f *fixture) task(id, script string) string {
	f.t.Helper()
	q := f.request(id, script)
	f.permit("summary", actions, q.Settings)
	f.trust(q.Settings)
	return f.start(q)
}

// copied is the digest that a retry of the same request has to repeat.
func (f *fixture) copied(task string) string {
	f.t.Helper()
	var spec Spec
	must(f.t, load(f.s, specFile(task), &spec))
	return spec.Copy.SHA256
}

func (f *fixture) advance(task, state, waiting string) State {
	f.t.Helper()
	st, e := f.Advance(context.Background(), task)
	must(f.t, e)
	if st.State != state || st.Waiting != waiting {
		f.t.Fatalf("got %+v, want %s %s", st, state, waiting)
	}
	return st
}
func (f *fixture) show(task string) View {
	f.t.Helper()
	v, e := f.Show(task)
	must(f.t, e)
	return v
}

// proposal finds what a script calls by an alias.
func (f *fixture) aliased(name string) *branch.Proposal {
	list, e := f.d.Proposals()
	must(f.t, e)
	scope := map[string]string{"$group": "group", "$global": "batch"}[name]
	for _, p := range list {
		if p.Base.Run == f.base && p.Scope == scope && strings.HasPrefix(p.CreatedBy, "model:") {
			return &p
		}
	}
	return nil
}

// authorize is the researcher's decision on a previewed proposal.
func (f *fixture) authorize(name string) string {
	f.t.Helper()
	p := f.aliased(name)
	a, e := f.d.Authorize("tester", "", []branch.Item{{Proposal: p.ID, Version: f.previewed(p)}}, 1)
	must(f.t, e)
	return a.ID
}

// aliases replaces the script's names with what a model reads in its request.
func (f *fixture) aliases(raw []byte) []byte {
	pairs := []string{}
	names, _ := filepath.Glob(f.work + "/jobs/*/job.json")
	for _, name := range names {
		j, e := f.s.Get(filepath.Base(filepath.Dir(name)))
		if e != nil || j.Kind != "tool_call" || j.Tool != "request_run" {
			continue
		}
		if p := f.aliased("$group"); p != nil && j.Proposal == p.ID {
			pairs = append(pairs, `"$group_run"`, `"`+j.ID+`"`)
			break
		}
	}
	for _, name := range []string{"$group", "$global"} {
		if p := f.aliased(name); p != nil {
			pairs = append(pairs, `"`+name+`"`, `"`+jobs.ID(p.RequestID)+`"`)
		}
	}
	pairs = append(pairs, `"$base"`, `"`+f.base+`"`)
	return []byte(strings.NewReplacer(pairs...).Replace(string(raw)))
}

type scripted struct {
	model.Provider
	f *fixture
}

func (f *fixture) provider(s model.Settings) (model.Provider, error) {
	p, e := model.Open(s)
	return scripted{p, f}, e
}
func (p scripted) Send(ctx context.Context, q model.Request) (model.Response, error) {
	body, e := p.Body(q)
	if e != nil {
		return model.Response{}, e
	}
	p.f.mu.Lock()
	p.f.bodies = append(p.f.bodies, body)
	n := len(p.f.bodies)
	p.f.mu.Unlock()
	if p.f.cut != nil && p.f.cut(n) {
		return model.Response{}, model.ErrLost
	}
	out, e := p.Provider.Send(ctx, q)
	for i, c := range out.ToolCalls {
		out.ToolCalls[i].Arguments = p.f.aliases(c.Arguments)
	}
	if e == nil && p.f.edit != nil {
		p.f.edit(q.Turn+1, &out)
	}
	return out, e
}
func (f *fixture) sent() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.bodies) }

// everywhere finds text in the files of the workspace.
func (f *fixture) everywhere(text string) []string {
	f.t.Helper()
	var out []string
	must(f.t, filepath.WalkDir(f.work, func(p string, d fs.DirEntry, e error) error {
		if e != nil || d.IsDir() {
			return e
		}
		b, e := os.ReadFile(p)
		if errors.Is(e, os.ErrNotExist) {
			return nil
		}
		if strings.Contains(string(b), text) {
			out = append(out, p)
		}
		return e
	}))
	return out
}
func (f *fixture) events(kind string) []jobs.Event {
	f.t.Helper()
	list, e := f.s.Read(&jobs.Cursor{})
	must(f.t, e)
	return slices.DeleteFunc(list, func(e jobs.Event) bool { return e.Type != kind })
}
func (f *fixture) job(id string) *jobs.Job {
	f.t.Helper()
	j, e := f.s.Get(id)
	must(f.t, e)
	return j
}
func states(list []Layer) string {
	var out []string
	for _, l := range list {
		if l.State == "present" {
			out = append(out, l.Name)
		}
	}
	return strings.Join(out, " ")
}

func TestNormal(t *testing.T) {
	t.Parallel()
	f := setup(t)
	id := f.task("normal", "model/normal.json")
	st := f.advance(id, "waiting", "authorization")
	if f.sent() != 5 || f.job(st.Job).Outcome != "blocked" {
		t.Fatal(f.sent(), string(encode(f.show(id))))
	}
	if got := states(f.show(id).Evidence); got != "plan command" {
		t.Fatal(got)
	}
	f.authorize("$group")
	f.advance(id, "completed", "")
	v := f.show(id)
	if len(v.Turns) != 8 || f.sent() != 8 || v.Turns[0].Text != "读取基准。" {
		t.Fatal(len(v.Turns), f.sent(), v.Turns[0].Text)
	}
	if got := states(v.Evidence); got != "plan command execution artifacts" {
		t.Fatal(got)
	}
	call := f.job(st.Job)
	run := f.job(v.Turns[4].Calls[0].RunJob)
	if run.Continues != call.ID || run.OriginStep != call.OriginStep || run.Outcome != "succeeded" {
		t.Fatal(string(encode(run)))
	}
	// 101 to 108 in, 21 to 28 out.
	if v.Usage.Settled != 836+196 || v.Usage.Held != 0 {
		t.Fatal(string(encode(v.Usage)))
	}
	// Two adoptions from before decisions had records of their own: one that met an
	// opposite one, and one that is about other bytes. Neither decides about this run.
	p, e := f.d.Proposal(run.Proposal)
	must(t, e)
	must(t, os.MkdirAll(filepath.Join(f.work, "adoptions"), 0700))
	for id, edit := range map[string]func(*branch.Adoption){
		"adopt-undetermined": func(a *branch.Adoption) { a.Status, a.Conflicts = "undetermined", []string{"adopt-other"} },
		"adopt-otherbytes":   func(a *branch.Adoption) { a.RunSHA256 = strings.Repeat("0", 64) },
	} {
		a := branch.Adoption{Schema: "ariadne.adoption/v1", ID: id, Study: "t01", Synthetic: true, Proposal: run.Proposal, Run: run.Receipt.Run, RunSHA256: run.Receipt.RunSHA256,
			By: "earlier", At: time.Now().UTC().Format(time.RFC3339Nano), Status: "adopted", Scope: p.Scope, Reason: p.Reason, Changes: p.Changes, Conflicts: []string{}}
		edit(&a)
		must(t, os.WriteFile(filepath.Join(f.work, "adoptions", id+".json"), encode(a), 0600))
	}
	f.open()
	if all, e := f.d.Adoptions(); e != nil || len(all) != 2 {
		t.Fatal(all, e)
	}
	if got := states(f.show(id).Evidence); got != "plan command execution artifacts" {
		t.Fatal(got)
	}
	f.adopt(run)
	if got := states(f.show(id).Evidence); got != "plan command execution artifacts adoption" {
		t.Fatal(got)
	}
}

func (f *fixture) adopt(run *jobs.Job) {
	f.t.Helper()
	_, e := f.d.Adopt(run.Proposal, run.Receipt.Run, "tester")
	must(f.t, e)
}
