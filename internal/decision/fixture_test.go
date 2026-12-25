package decision

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
	versionfs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var study = record.Study{ID: "t01", Synthetic: true}

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func read(t *testing.T, p string) []byte { t.Helper(); b, e := os.ReadFile(p); must(t, e); return b }
func encode(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return b
}

// fixture has the archived runs base and user of one synthetic study.
type fixture struct {
	*branch.Dispatcher
	runs, work, base, user string
	n                      int
}

// Runs are archived once. Every test works on its own copy.
var archiveDir string
var archived = sync.OnceValues(func() (map[string]string, error) {
	ids := map[string]string{}
	dir, e := os.MkdirTemp("", "decision-archive-")
	if e != nil {
		return nil, e
	}
	archiveDir, ids["dir"] = dir, dir
	ids["base"], e = archive(dir, "base", "", true)
	if e == nil {
		ids["user"], e = archive(dir, "user", "", true)
	}
	return ids, e
})

func TestMain(m *testing.M) {
	code := m.Run()
	if archiveDir != "" { // the child processes have none
		os.RemoveAll(archiveDir)
	}
	os.Exit(code)
}

// archive runs one manifest of the synthetic study, or of the real one with the
// same id. gate holds the previews of it back until a file named go appears in
// it.
func archive(runs, name, gate string, synthetic bool) (string, error) {
	src, e := os.MkdirTemp("", "decision-source-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(src)
	if e = os.CopyFS(src, os.DirFS("../../examples/p02-three-maps/t01")); e != nil {
		return "", e
	}
	// The check of a new batch runs the cleaning twice more. The dispatcher
	// tests it, and here it would only take time.
	var levers map[string]any
	raw, _ := os.ReadFile(src + "/levers.json")
	if e = json.Unmarshal(raw, &levers); e != nil {
		return "", e
	}
	delete(levers, "batch")
	files := map[string][]byte{"levers.json": encode(levers)}
	if gate != "" {
		raw, _ = os.ReadFile(src + "/scripts/pipeline.py")
		files["scripts/pipeline.py"] = bytes.Replace(raw, []byte("    clean.clean(args)"), []byte("    if args.preview:\n        import time,pathlib\n        d=pathlib.Path('"+gate+"')\n        (d/'ready').touch()\n        while not (d/'go').exists(): time.sleep(.02)\n    clean.clean(args)"), 1)
	}
	file := src + "/" + name + ".manifest.json"
	var m map[string]any
	raw, _ = os.ReadFile(file)
	if e = json.Unmarshal(raw, &m); e != nil {
		return "", e
	}
	if !synthetic {
		raw, _ = os.ReadFile(src + "/" + name + ".lineage.json")
		files[name+".lineage.json"] = bytes.Replace(raw, []byte(`"synthetic": true`), []byte(`"synthetic": false`), 1)
		m["synthetic"] = false
	}
	for _, v := range m["files"].([]any) {
		x := v.(map[string]any)
		if data := files[x["path"].(string)]; data != nil {
			x["sha256"] = versionfs.Hash(data)
			e = errors.Join(e, os.WriteFile(src+"/"+x["path"].(string), data, 0600))
		}
	}
	if e = errors.Join(e, os.WriteFile(file, encode(m), 0600)); e != nil {
		return "", e
	}
	if !synthetic { // nobody confirmed this one yet
		if m["confirmation"].(map[string]any)["digest"], e = baseline.Digest(file); e != nil {
			return "", e
		}
		if e = os.WriteFile(file, encode(m), 0600); e != nil {
			return "", e
		}
	}
	line, code, e := baseline.Run(file, runs)
	if e != nil || code != 0 {
		return "", errors.Join(e, errors.New(line))
	}
	return strings.Fields(line)[1], nil
}

func setup(t *testing.T) *fixture {
	t.Helper()
	ids, e := archived()
	must(t, e)
	tmp := t.TempDir()
	f := &fixture{runs: tmp + "/runs", work: tmp + "/work", base: ids["base"], user: ids["user"]}
	must(t, os.CopyFS(f.runs, os.DirFS(ids["dir"])))
	must(t, os.Mkdir(f.work, 0700))
	f.open(t)
	t.Cleanup(func() { f.Close() })
	return f
}
func (f *fixture) open(t *testing.T) {
	t.Helper()
	if f.Dispatcher != nil {
		f.Close()
	}
	var e error
	f.Dispatcher, e = branch.Open(f.runs, f.work)
	must(t, e)
}
func (f *fixture) id(prefix string) string {
	f.n++
	return prefix + "-" + string(rune('a'+f.n/26)) + string(rune('a'+f.n%26))
}

const unit, other = "08-2025-05", "08-2025-04"

func (f *fixture) selection(t *testing.T, run string, keys ...string) string {
	t.Helper()
	r := lineage.Open(filepath.Join(f.runs, run))
	var items []any
	for _, key := range keys {
		v, e := r.Record(key)
		must(t, e)
		items = append(items, map[string]any{"run": run, "record": key, "start": 0, "end": 1, "text": string([]rune(*v.Text)[:1]), "record_sha256": versionfs.Hash([]byte(*v.Text)), "unit": v.Unit, "state": "ok", "path_up": v.PathUp, "stop": v.Stop, "source": v.Source, "rule_version": v.Membership.RuleVersion, "label_version": v.Membership.LabelVersion})
	}
	req := versionfs.Hash([]byte(strings.Join(keys, ",")))[:32]
	id := "sel-" + versionfs.Hash([]byte(run + "\n" + req))[:32]
	file := f.work + "/selections/" + id + "/selection.json"
	if _, e := os.Stat(file); e == nil {
		return id // it is pinned by its digest
	}
	must(t, os.MkdirAll(filepath.Dir(file), 0700))
	must(t, os.WriteFile(file, encode(map[string]any{"schema": "ariadne.selection/v1", "id": id, "context": lineage.Context{Study: r.Declaration.Study.ID, Branch: r.Declaration.Branch.ID, Run: run, Map: "tree", Object: lineage.Object{Kind: "coefficient", ID: "x"}, Sample: []string{}}, "request_id": req, "items": items, "synthetic": r.Declaration.Synthetic, "question": r.Declaration.Study.Question, "note": "合成", "status": "ok", "created_at": time.Now().UTC()}), 0600))
	return id
}

func (f *fixture) propose(t *testing.T, run, scope string, c branch.Change) *branch.Proposal {
	t.Helper()
	in := branch.Input{RequestID: f.id("propose"), Base: branch.Base{Run: run}, Scope: scope, Changes: []branch.Change{c}, Reason: "合成提案理由", Label: "合成", Purpose: "核对", CreatedBy: "proposer"}
	if scope != "batch" {
		in.Selection = &branch.Reference{ID: f.selection(t, run, "c00650")}
	}
	p, e := f.Propose(in)
	must(t, e)
	return p
}

var restore = branch.Change{Lever: "restore", Add: []string{unit}}
var global = branch.Change{Lever: "dedupe", Old: "text", New: "all"}
var elsewhere = branch.Change{Lever: "dedupe", Old: "user", New: "all"} // from the run user

func (f *fixture) authorize(t *testing.T, p *branch.Proposal) branch.Request {
	t.Helper()
	v, e := f.Preview(p.ID)
	must(t, e)
	a, e := f.Authorize("authorizer", "合成授权", []branch.Item{{Proposal: p.ID, Version: v.Version}}, 1)
	must(t, e)
	return branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: f.id("run"), RequestedBy: "authorizer"}
}

// result proposes, authorizes and runs one change.
func (f *fixture) result(t *testing.T, run, scope string, c branch.Change) (*branch.Proposal, string) {
	t.Helper()
	p := f.propose(t, run, scope, c)
	r, e := f.Run(f.authorize(t, p))
	must(t, e)
	if r.Status != "succeeded" {
		t.Fatal(r)
	}
	return p, r.Run
}

func (f *fixture) request(kind string) Request {
	return Request{RequestID: f.id(strings.ReplaceAll(kind, "_", "-")), Study: study, Kind: kind, By: "decider", Reason: "合成理由"}
}
func (f *fixture) adoption(p *branch.Proposal, run string) Request {
	r := f.request(record.AdoptException)
	r.Exception = &record.Exception{Proposal: p.ID, Run: run}
	return r
}
func (f *fixture) withdrawal(id string, point ...int) Request {
	r := f.request(record.Withdraw)
	r.Withdraw = &Withdraw{TargetDecision: id}
	if point != nil {
		r.Withdraw.FromPoint = &point[0]
	}
	return r
}
func (f *fixture) deferral(p *branch.Proposal) Request {
	r := f.request(record.Defer)
	r.Hold = &Hold{Proposal: p.ID, ReopenCondition: "有新的合成证据", Impact: record.Impact{Scope: "proposal", ID: p.ID}}
	return r
}
func (f *fixture) choice(run string, base int) Request {
	r := f.request(record.Mainline)
	r.Mainline = &record.Choice{Run: run, Scope: "整支", BaseVersion: base}
	return r
}

func (f *fixture) examine(t *testing.T, r Request) *Preview {
	t.Helper()
	p, e := Examine(f.Dispatcher, r)
	must(t, e)
	return p
}

// decide previews a decision and confirms it.
func (f *fixture) decide(t *testing.T, r Request) *record.Decision {
	t.Helper()
	r.PreviewSHA256 = f.examine(t, r).SHA256
	x, e := Decide(f.Dispatcher, r)
	must(t, e)
	return x
}

func (f *fixture) save(t *testing.T, branch, node, text string, base int) *notes.Version {
	t.Helper()
	v, e := notes.Save(f.work, notes.Write{Key: notes.Key{Study: refs.Study(study), Branch: branch, Node: node}, BaseVersion: base, Note: notes.Note{Text: text, RequestID: f.id("note")}})
	must(t, e)
	return v
}
func (f *fixture) note(t *testing.T, branch, node string, version int) string {
	t.Helper()
	v, e := notes.Read(f.work, notes.Key{Study: refs.Study(study), Branch: branch, Node: node}, version)
	must(t, e)
	return v.Text
}

// channel confirms an agent and lets it send requests that cost 7 each.
func (f *fixture) channel(t *testing.T) {
	t.Helper()
	x := policy.Executor{Kind: "cli", Workdir: t.TempDir()}
	x.Tool.Path, x.Tool.Name, x.Tool.Version = t.TempDir()+"/tool", "synthetic", "1"
	must(t, os.WriteFile(x.Tool.Path, []byte("synthetic"), 0700))
	x, e := policy.Measure(x, nil)
	must(t, e)
	s := calls(f.Dispatcher)
	must(t, policy.ConfirmExecutor(s, x, true))
	grant := policy.Grant{ID: "call", Fingerprint: x.Fingerprint(), Action: "model_call", Object: excerpt, ExpiresAt: time.Now().Add(time.Hour)}
	must(t, policy.Publish(s, policy.Policy{Study: "t01", Synthetic: jobs.Synthetic, Channels: map[string]policy.Channel{"synthetic": {Fingerprint: x.Fingerprint(), Autonomy: "trial", Egress: "summary"}}, Grants: []policy.Grant{grant}}, true, 0))
	must(t, budget.Publish(s, budget.Config{Prices: map[string]int64{"synthetic/model_call": 7}}, true, 0))
}

var excerpt = policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: "synthetic"}

// calls is the store through which that agent works.
func calls(d *branch.Dispatcher) *jobs.Store {
	s := d.Jobs()
	policy.Attach(s, func(*jobs.Job) (policy.Object, error) { return excerpt, nil })
	return s
}

// turn is one request of the agent.
func turn(t *testing.T, s *jobs.Store, request, task string) jobs.Binding {
	t.Helper()
	p, e := policy.Current(s, refs.Study{ID: "t01", Synthetic: true})
	must(t, e)
	return jobs.Binding{RequestID: request, StepKey: request, OriginStep: request, TaskID: task, Kind: "model_turn", Executor: p.Channels["synthetic"].Fingerprint, PolicyVersion: p.Version, GrantIDs: []string{"call"}, ContextID: "ctx", ContextSHA256: strings.Repeat("0", 64)}
}

// agent lets the agent of the channel preview and run changes of the base too.
func (f *fixture) agent(t *testing.T) branch.Agent {
	t.Helper()
	f.channel(t)
	s := calls(f.Dispatcher)
	p, e := policy.Current(s, refs.Study{ID: "t01", Synthetic: true})
	must(t, e)
	v, e := baseline.OpenVerified(f.runs + "/" + f.base)
	must(t, e)
	defer v.Close()
	o := policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: v.RunSHA256(), Scopes: []string{"batch"}}
	for _, x := range v.Manifest.Files {
		if x.Role == "script" {
			o.Scripts = append(o.Scripts, x.SHA256)
		}
	}
	a := branch.Agent{Executor: p.Channels["synthetic"].Fingerprint, GrantIDs: []string{"view", "execute"}, PolicyVersion: p.Version + 1}
	for i, action := range []string{"preview", "run_derived"} {
		p.Grants = append(p.Grants, policy.Grant{ID: a.GrantIDs[i], Fingerprint: a.Executor, Action: action, Object: o, ExpiresAt: time.Now().Add(time.Hour)})
	}
	must(t, policy.Publish(s, p, true, p.Version))
	return a
}

// call records a tool call of the agent. One that asks for a run lacks the
// authorization.
func (f *fixture) call(t *testing.T, a branch.Agent, task, id, tool, proposal string) *jobs.Job {
	t.Helper()
	done := func(s *jobs.Store) func(*jobs.Job) error {
		return func(j *jobs.Job) error {
			return errors.Join(s.Accept(j.ID, "provider"), s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}), s.Settle(j.ID, "provider", 0))
		}
	}
	s := calls(f.Dispatcher)
	parent, e := s.ExecuteExternal(turn(t, s, id+"-turn", task), done(s))
	must(t, e)
	b := jobs.Binding{Kind: "tool_call", Tool: tool, TaskID: task, Parent: parent.ID, StepKey: id, OriginStep: id, RequestID: id, CallID: id, ArgumentsSHA256: strings.Repeat("0", 64), Executor: a.Executor, GrantIDs: a.GrantIDs, PolicyVersion: a.PolicyVersion, Proposal: proposal}
	var j *jobs.Job
	if tool == "request_run" {
		j, e = s.BlockRun(b, []string{"authorization"})
	} else {
		// Only the parentage of this call matters, so no policy looks at it.
		raw, one := &jobs.Store{Root: s.Root}, budget.Request{Study: "t01", Synthetic: jobs.Synthetic, Channel: "synthetic", Grant: "view", Local: budget.LocalProcess(b.Kind), Seconds: 1}
		raw.Reserve = func(j *jobs.Job) error { return budget.Reserve(raw, j, one) }
		raw.Charge = func(j *jobs.Job, k string, n int64) error { return budget.Charge(raw, j, k, n) }
		j, e = raw.ExecuteExternal(b, done(raw))
	}
	must(t, e)
	return j
}

// view records that the researcher opened a run.
func (f *fixture) view(t *testing.T, run string) {
	t.Helper()
	x, e := f.Facts(run)
	must(t, e)
	at := session.Place{Branch: x.Branch, Run: run, RunSHA256: x.RunSHA256, Map: "tree", Object: session.Object{Kind: "run", ID: run, Version: x.RunSHA256}}
	at.Context = lineage.Context{Study: "t01", Branch: x.Branch, Run: run, Map: "tree", Object: lineage.Object{Kind: "run", ID: run}, Sample: []string{}}
	s := session.Store{Workspace: f.work, Study: refs.Study(study)}
	_, e = s.Append(session.Event{Actor: "researcher", Type: "view", RequestID: f.id("view"), Pos: &session.Position{Place: at, Viewport: session.Viewport{Map: "tree", Zoom: 1}, Filters: map[string]json.RawMessage{}}})
	must(t, e)
}

func (f *fixture) log(t *testing.T) record.Log {
	t.Helper()
	all, e := record.All(f.Workspace())
	must(t, e)
	return all
}

var errCut = errors.New("cut")

// cut makes the dispatcher fail at one point, as if the process had ended.
func (f *fixture) cut(stage string) {
	f.Configure = func(s *jobs.Store) {
		s.Fault = func(at string) error {
			if at == stage {
				return errCut
			}
			return nil
		}
	}
}

// files returns the digest of everything below some directories.
func files(t *testing.T, dirs ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, dir := range dirs {
		must(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
			if e == nil && d.Type().IsRegular() && !strings.HasPrefix(d.Name(), "._") {
				out[p] = versionfs.Hash(read(t, p))
			}
			return e
		}))
	}
	return out
}

// kept fails if a file that was there is gone or different.
func kept(t *testing.T, before, after map[string]string) {
	t.Helper()
	for _, p := range slices.Sorted(maps.Keys(before)) {
		if after[p] != before[p] {
			t.Error("changed", filepath.Base(filepath.Dir(p))+"/"+filepath.Base(p))
		}
	}
}
