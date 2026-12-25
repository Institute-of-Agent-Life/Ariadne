package reasoning

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/clock"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust/testdata/app"
)

const root = "../.."

var (
	study = app.Study
	me    = refs.Researcher()
	other = refs.Assistant("job-1", "seat-a")
)

// The estimate of x is negative in the study as it is, and positive in the one
// with its outcome turned around.
var set = sync.OnceValues(func() (*app.Set, error) {
	turned := map[string]func([]byte) []byte{"data/panel.csv": app.Negated}
	common := map[string]string{"--sample": "common_lag"}
	// Here the model with the interaction has one more term.
	more := map[string]func([]byte) []byte{"model.json": func(b []byte) []byte {
		return regexp.MustCompile(`"x",\s*"x_dev3"`).ReplaceAll(b, []byte(`"x", "x_dev3", "lag_x"`))
	}}
	return app.Build(root, map[string]app.Case{
		"minus":    {Manifest: "s002"},
		"again":    {Manifest: "s002", Files: map[string]func([]byte) []byte{"data/notices.csv": func(b []byte) []byte { return append(b, '\n') }}},
		"plus":     {Manifest: "s002", Files: turned},
		"settings": {Manifest: "s004"},
		"level":    {Manifest: "s020"},
		"wide":     {Manifest: "s018"},
		"bent":     {Manifest: "s018", Files: script(`x_dev3=x[k]*int(r["dev3"])`, `x_dev3=1.5*x[k]*int(r["dev3"])`)},
		"less":     {Manifest: "s018", Files: script(`    frames = {"base":frame}`+"\n", `    (OUT/"frame.csv").write_text("\n".join((OUT/"frame.csv").read_text().splitlines()[:-1])+"\n")`+"\n"+`    frames = {"base":frame}`+"\n")},
		"quoted":   {Manifest: "s018", Files: script(`interaction[item] = {k:b[k] for k in ("estimate","ci","n")}`, `interaction[item] = {"estimate":str(b["estimate"]),"ci":b["ci"],"n":b["n"]}`)},
		"twofold":  {Manifest: "s018", Files: script(`interaction[item] = {k:b[k] for k in ("estimate","ci","n")}`, `interaction[item] = {"estimate":b["estimate"],"ci":[b["ci"][0]-(item==term),b["ci"][1]],"n":b["n"]}`)},
		"almost":   {Manifest: "s018", Files: then(rows("frame", `r | {"dev3": "1.00000000000000001" if r["dev3"] else 0} for r in frame`))},
		"endless":  {Manifest: "s018", Files: then(rows("frame", `r | {"dev3": "1e-999999999" if not r["dev3"] else 1} for r in frame`))},
		"moved":    {Manifest: "s018", Files: elsewhere(`r`)},
		"moved1":   {Manifest: "s002", Files: elsewhere(`r`)},
		"moved2":   {Manifest: "s002", Flags: common, Files: elsewhere(`r`)},
		"moved3":   {Manifest: "s018", Flags: common, Files: elsewhere(`r`)},
		"other":    {Manifest: "s018", Files: elsewhere(`r | {"dev3": 1-r["dev3"]}`)},
		"miscount": {Manifest: "s018", Files: script(`interaction[item] = {k:b[k] for k in ("estimate","ci","n")}`, `interaction[item] = dict({k:b[k] for k in ("estimate","ci")},n=b["n"]-(item!=term))`)},
		"common":   {Manifest: "s002", Flags: common},
		"split":    {Manifest: "s018", Flags: common},
		"common2":  {Manifest: "s002", Flags: common, Files: more},
		"split2":   {Manifest: "s018", Flags: common, Files: more},
		"minus2":   {Manifest: "s002", Files: more},
	})
})

func TestMain(m *testing.M) {
	code := m.Run()
	if s, _ := set(); s != nil {
		os.RemoveAll(s.Dir)
	}
	os.Exit(code)
}

// script changes the program of a run. What it writes is then wrong in one way.
func script(old, next string) map[string]func([]byte) []byte {
	return map[string]func([]byte) []byte{"scripts/pipeline.py": app.Swap(old, next)}
}

// then adds a line to the program, after it has written its frame.
func then(line string) map[string]func([]byte) []byte {
	const next = `    frames = {"base":frame}` + "\n"
	return script(next, "    "+line+"\n"+next)
}

// rows writes a file with other rows than the ones that were estimated on.
func rows(file, row string) string {
	return `(OUT/"` + file + `.csv").write_text(encode([` + row + `]))`
}

// elsewhere has the frame in another file, which the audit declaration names. The
// usual one has a row less.
func elsewhere(row string) map[string]func([]byte) []byte {
	declared := `{k:v for k,v in (` + row + `).items() if k!="x_dev3" or k in terms}`
	out := then(rows("sample", declared+" for r in frame") + "; " + rows("frame", "r for r in frame[:-1]"))
	out["audit.json"] = app.Swap(`"out/frame.csv"`, `"out/sample.csv"`)
	return out
}

type fakeClock struct {
	at        time.Time
	untrusted bool
	lost      bool
	call      func() // runs before each reading
}

func (c *fakeClock) Effective() (clock.Reading, error) {
	if c.call != nil {
		c.call()
	}
	return clock.Reading{At: c.at, Wall: c.at, Trusted: !c.untrusted, Lost: c.lost}, nil
}

type lab struct {
	*Store
	t     *testing.T
	set   *app.Set
	clock *fakeClock
	n     int
}

// setup opens a workspace whose archive has the named runs. Its clock stands an
// hour before all of them.
func setup(t *testing.T, names ...string) *lab {
	t.Helper()
	s, e := set()
	app.Must(t, e)
	runs, work := t.TempDir(), t.TempDir()
	l := &lab{t: t, set: s, clock: &fakeClock{at: ended(t, s, "minus").Add(-time.Hour)}}
	l.Store = &Store{Clock: l.clock, Runs: runs, Workspace: work}
	l.arrive(names...)
	l.open()
	return l
}

func ended(t *testing.T, s *app.Set, name string) time.Time {
	t.Helper()
	v, e := baseline.OpenVerified(s.Dir + "/" + s.IDs[name])
	app.Must(t, e)
	defer v.Close()
	at, e := time.Parse(time.RFC3339Nano, v.Record.EndedAt)
	app.Must(t, e)
	return at
}

// open starts over, as after a crash.
func (l *lab) open() {
	l.t.Helper()
	d, e := branch.Open(l.Runs, l.Workspace)
	app.Must(l.t, e)
	work, e := os.OpenRoot(l.Workspace)
	app.Must(l.t, e)
	l.t.Cleanup(func() { d.Close(); work.Close() })
	l.Dispatcher = d
	l.Journal = &refs.Journal{Root: work, Proposer: d}
	l.Journal.External = refs.Registry{"hypothesis": l.Store, "explanation": l.Store, "finding": l.Store, "run": refs.Archive{Runs: l.Runs, Trust: d.Trusted}}
}

func (l *lab) arrive(names ...string) { l.t.Helper(); l.set.Arrive(l.t, l.Runs, names...) }
func (l *lab) id(name string) string {
	l.t.Helper()
	if l.set.IDs[name] == "" {
		l.t.Fatal("no run " + name)
	}
	return l.set.IDs[name]
}
func (l *lab) run(name string) Tested { return Tested{l.id(name), app.SHA(l.t, l.set.Dir, l.id(name))} }

func (l *lab) next(prefix string) string {
	l.n++
	return prefix + "-" + string(rune('a'+l.n/26)) + string(rune('a'+l.n%26))
}

func refused(t *testing.T, e, want error) {
	t.Helper()
	if !errors.Is(e, want) {
		t.Errorf("got %v, want %v", e, want)
	}
}

func equal[T any](t *testing.T, got, want T) {
	t.Helper()
	a, e := json.Marshal(got)
	app.Must(t, e)
	b, e := json.Marshal(want)
	app.Must(t, e)
	if string(a) != string(b) {
		t.Fatalf("got  %s\nwant %s", a, b)
	}
}

// model reads what a run was asked to estimate.
func (l *lab) model(name string) *estmodel.Model {
	l.t.Helper()
	m, e := estmodel.Open(l.set.Dir, l.id(name))
	app.Must(l.t, e)
	return m
}

// predict is a prediction about x with the settings and the sample of a run.
func (l *lab) predict(name, direction string) Prediction {
	l.t.Helper()
	m := l.model(name)
	return Prediction{Estimand: Estimand{"y", "x"}, Direction: direction, Level: "0.95", Settings: Settings{m.Expected}, Sample: Sample{"frame_keys", keysSHA(m.Keys)}}
}

func (l *lab) hypothesis(q Prediction) HypothesisRequest {
	return HypothesisRequest{RequestID: l.next("hyp"), Statement: "合成假设", Prediction: q,
		WouldChangeMind: []Change{{"alt", "合成区间反向", "run"}}}
}

func (l *lab) register(q HypothesisRequest) HypothesisView {
	l.t.Helper()
	h, e := l.Hypothesize(study, me, q)
	app.Must(l.t, e)
	return h
}

func (l *lab) evaluate(h HypothesisView) Evaluation {
	l.t.Helper()
	e, err := l.Evaluate(study, h.ID, h.Version)
	app.Must(l.t, err)
	return e
}

// material keeps a text in the library and registers it.
func (l *lab) material(text, work, version string) Material {
	l.t.Helper()
	m, e := l.AddEvidence(study, me, l.literature(text, work, version))
	app.Must(l.t, e)
	return m
}

func (l *lab) literature(text, work, version string) EvidenceRequest {
	l.t.Helper()
	sha := fs.Hash([]byte(text))
	app.Must(l.t, l.Journal.Keep(study, "files/"+sha, []byte(text)))
	return EvidenceRequest{RequestID: l.next("evi"), Kind: "literature", File: File{"合成.txt", sha}, Work: Work{work, version}, Title: "合成 " + text}
}

// decide makes a decision the way the researcher does: with a preview first.
func (l *lab) decide(r decision.Request) *record.Decision {
	l.t.Helper()
	r.RequestID, r.Study, r.By, r.Reason = l.next("dec"), study, "tester", "合成理由"
	v, e := decision.Examine(l.Dispatcher, r)
	app.Must(l.t, e)
	r.PreviewSHA256 = v.SHA256
	d, e := decision.Decide(l.Dispatcher, r)
	app.Must(l.t, e)
	return d
}

func (l *lab) reject(kind, id string, version int, sha string) *record.Decision {
	l.t.Helper()
	return l.decide(decision.Request{Kind: record.Reject, Hold: &decision.Hold{Target: &record.Ref{Kind: kind, ID: id, Version: version, SHA256: sha}, ReopenCondition: "补齐材料", Impact: record.Impact{Scope: kind, ID: id}}})
}

func (l *lab) withdraw(id string) {
	l.t.Helper()
	l.decide(decision.Request{Kind: record.Withdraw, Withdraw: &decision.Withdraw{TargetDecision: id}})
}

// grounds spells out two reasons of a rejection.
func (l *lab) grounds(d *record.Decision, considered ...string) Rejection {
	l.t.Helper()
	r, e := l.WriteReasons(study, me, d.ID, ReasonsRequest{RequestID: l.next("why"), Reasons: []Reason{{"short", "期数不足", "八个月"}, {"shared", "样本同源", "独立资料"}}, Considered: append([]string{}, considered...)})
	app.Must(l.t, e)
	return r
}

func (r Rejection) frozen() Frozen {
	return Frozen{r.Decision, r.DecisionSHA256, r.Version, r.SHA256}
}

func (l *lab) ask(r Rejection, list ...Address) ReopenRequest {
	return ReopenRequest{RequestID: l.next("ask"), Rejection: r.frozen(), Addresses: list}
}

func (l *lab) reopen(r Rejection, list ...Address) Reopened {
	l.t.Helper()
	x, e := l.Reopen(study, other, l.ask(r, list...))
	app.Must(l.t, e)
	return x
}

func answer(reason string, evidence ...string) Address {
	return Address{reason, evidence, "合成论证"}
}

// rejected is a hypothesis that was rejected after one material was considered.
func (l *lab) rejected() (HypothesisView, *record.Decision, Rejection, Material) {
	l.t.Helper()
	h := l.register(l.hypothesis(l.predict("minus", "positive")))
	d := l.reject("hypothesis", h.ID, h.Version, h.SHA256)
	pre := l.material("pre", "study-A", "preprint")
	return h, d, l.grounds(d, pre.ID), pre
}

// crash runs fn in a journal that stops for good at a point.
func (l *lab) crash(at string, fn func() error) {
	l.t.Helper()
	stop := errors.New("crash")
	reached := false
	func() {
		defer func() {
			if x := recover(); x != nil && x != stop {
				panic(x)
			}
		}()
		l.Journal.Fault = func(p string) {
			if p == at && !reached {
				reached = true
				panic(stop)
			}
		}
		_ = fn()
	}()
	if !reached {
		l.t.Fatal("never came to " + at)
	}
	l.open()
}

func (l *lab) files(dir string) map[string]string {
	l.t.Helper()
	return app.Tree(l.t, l.Workspace+"/"+dir)
}

// spoil changes a file and returns what puts it back.
func (l *lab) spoil(name string, edit func([]byte) []byte) func() {
	l.t.Helper()
	file := l.Workspace + "/" + name
	b, e := os.ReadFile(file)
	app.Must(l.t, e)
	if next := edit(append([]byte{}, b...)); next == nil {
		app.Must(l.t, os.Remove(file))
	} else {
		app.Must(l.t, os.WriteFile(file, next, 0600))
	}
	return func() { app.Must(l.t, os.WriteFile(file, b, 0600)) }
}

func shorter(b []byte) []byte {
	lines := strings.SplitAfter(string(b), "\n")
	return []byte(strings.Join(lines[:len(lines)-2], ""))
}
func removed([]byte) []byte { return nil }

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	b, e := os.ReadFile(name)
	app.Must(t, e)
	return b
}
func readJSON(t *testing.T, name string, out any) {
	t.Helper()
	app.Must(t, json.Unmarshal(readFile(t, name), out))
}
