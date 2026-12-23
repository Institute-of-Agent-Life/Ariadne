package simulate

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const examples = "../../examples/p12-experiment/"

var (
	study = refs.Study{ID: "speed", Synthetic: true}
	me    = refs.Researcher()
	bot   = refs.Assistant("job-1", "seat-1")
	locks = []refs.Lock{refs.Library, refs.Models, refs.Protocols}
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func is(t testing.TB, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

// field expects the refusal of one field.
func field(t testing.TB, err error, name string) {
	t.Helper()
	if !errors.Is(err, refs.ErrInvalid) || !strings.HasSuffix(err.Error(), "："+name) {
		t.Fatalf("got %v, want a refusal of %s", err, name)
	}
}
func near(t testing.TB, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9*max(1, math.Abs(want)) {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
}
func sample[T any](t testing.TB, name string) (x T) {
	t.Helper()
	b, err := os.ReadFile(examples + name)
	must(t, err)
	if err := json.Unmarshal(b, &x); err != nil {
		t.Fatal(name, err)
	}
	return x
}
func ptr[T any](x T) *T { return &x }

// graph stands for the package that keeps the models.
type graph struct{}

func (graph) Draft(*refs.View, refs.Ref) (design.Draft, error) { return design.Draft{}, nil }
func (graph) Model(_ *refs.View, r refs.Ref) (design.Model, error) {
	return design.Model{Mediator: map[string]string{"warm": "warmth", "skill": "ability"}[r.ID]}, nil
}
func (graph) Measure(*refs.View, refs.Ref) (design.Measure, error) { return design.Measure{}, nil }
func (graph) Independent(*refs.View, refs.Ref, refs.Ref) (string, error) {
	return "yes", nil
}

// office stands for the job layer. Each group has a holder, as real jobs do, and
// the group is written down before anything else starts in it.
type office struct {
	mu      sync.Mutex
	dir     string
	jobs    map[string]Task
	asked   map[string]string
	price   int64
	revoked error
	calls   int
	opened  int
	groups  []int
	leave   bool // the end of a group ends nothing
	at      func(opened int)
	cleared []string
	lost    error // it cannot tell what is left of a job
}

func (o *office) Dispatch(_ refs.Actor, request string, t Task) (string, error) {
	if id := o.asked[request]; id != "" {
		if o.jobs[id] != t {
			return "", refs.ErrConflict
		}
		return id, nil
	}
	id := fmt.Sprintf("job-%d", len(o.jobs)+1)
	o.jobs[id], o.asked[request] = t, id
	return id, nil
}

var errNoGrant = errors.New("no grant")

func (o *office) Authorize(job string, t Task) (int64, error) {
	o.calls++
	if o.jobs[job] != t {
		return 0, errNoGrant
	}
	return o.price, o.revoked
}

func gone(group int) bool { return errors.Is(syscall.Kill(-group, 0), syscall.ESRCH) }

func end(group int) error {
	for range 500 {
		if gone(group) {
			return nil
		}
		_ = syscall.Kill(-group, syscall.SIGKILL)
		time.Sleep(10 * time.Millisecond)
	}
	return errors.New("still running")
}

func (o *office) Clear(job string) error {
	o.cleared = append(o.cleared, job)
	if o.lost != nil {
		return o.lost
	}
	b, err := os.ReadFile(filepath.Join(o.dir, job+".group"))
	if errors.Is(err, os.ErrNotExist) {
		return nil // nothing was started
	}
	if err != nil {
		return err
	}
	old, err := strconv.Atoi(string(b))
	if err != nil {
		return err
	}
	return end(old)
}

func (o *office) Open(job string) (*baseline.Control, func() error, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	file := filepath.Join(o.dir, job+".group")
	holder := exec.Command("/bin/cat")
	in, err := holder.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	holder.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err = holder.Start(); err != nil {
		return nil, nil, err
	}
	group := holder.Process.Pid
	o.opened++
	o.groups = append(o.groups, group)
	if o.at != nil {
		o.at(o.opened)
	}
	if err = os.WriteFile(file, []byte(strconv.Itoa(group)), 0o600); err != nil {
		return nil, nil, err
	}
	waited := make(chan struct{})
	go func() { _ = holder.Wait(); close(waited) }()
	c := &baseline.Control{PGID: group, JobID: job, Record: func(int, string) error { return nil }, Stop: func() { _ = syscall.Kill(-group, syscall.SIGKILL) }}
	return c, func() error {
		if o.leave {
			return nil
		}
		in.Close()
		err := end(group)
		<-waited
		return err
	}, nil
}

type lab struct {
	*Store
	t      testing.TB
	office *office
	folder string // the scripts of the study
	calls  int
}

func fresh(t testing.TB) *lab {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	must(t, err)
	t.Cleanup(func() { root.Close() })
	l := &lab{t: t, folder: t.TempDir(), office: &office{dir: t.TempDir(), jobs: map[string]Task{}, asked: map[string]string{}}}
	for _, name := range []string{"analyze.py", "inflated.py"} {
		b, err := os.ReadFile(examples + name)
		must(t, err)
		l.script(name, string(b))
	}
	l.Store = &Store{Design: &design.Store{Journal: &refs.Journal{Root: root}, Causal: graph{}}, Jobs: l.office,
		Files: func(refs.Study) (*os.Root, error) { return os.OpenRoot(l.folder) }}
	l.Design.Journal.External = refs.Registry{planKind: l.Store, resultKind: l.Store}
	l.Design.Simulated = l.Store
	return l
}

func (l *lab) script(name, text string) string {
	must(l.t, os.WriteFile(filepath.Join(l.folder, name), []byte(text), 0o600))
	return fs.Hash([]byte(text))
}

func (l *lab) head(id string, base int) design.Head {
	l.calls++
	return design.Head{RequestID: fmt.Sprintf("r%d", l.calls), ID: id, BaseVersion: base}
}

func (l *lab) put(kind, id string, content any) refs.Ref {
	l.t.Helper()
	r, err := l.Design.Journal.Write(refs.Request{Study: study, ID: l.head("", 0).RequestID, Op: "put", Body: id, By: me, Locks: locks},
		func(tx *refs.Tx) error { _, err := tx.Put(kind, id, 0, content); return err })
	must(l.t, err)
	return r.Outputs[0].Ref
}

// analysis is the main analysis of the sample. It belongs to no design.
func analysis(t testing.TB) design.Analysis {
	b, err := os.ReadFile(examples + "analysis.json")
	must(t, err)
	var a design.Analysis
	must(t, fs.Decode(b, &a))
	a.Design = nil
	return a
}

func (l *lab) analyse(change func(*design.Analysis)) refs.Ref {
	l.t.Helper()
	a := analysis(l.t)
	if change != nil {
		change(&a)
	}
	o, err := l.Design.SaveAnalysis(study, me, design.AnalysisRequest{Head: l.head("", 0), Analysis: a})
	must(l.t, err)
	return o.Ref
}

// edit changes one member of a JSON text.
func edit(t testing.TB, raw json.RawMessage, value any, path ...any) json.RawMessage {
	t.Helper()
	var x any
	must(t, json.Unmarshal(raw, &x))
	at := x
	for i, p := range path {
		last := i == len(path)-1
		switch p := p.(type) {
		case int:
			if last {
				at.([]any)[p] = value
			} else {
				at = at.([]any)[p]
			}
		case string:
			if last {
				at.(map[string]any)[p] = value
			} else {
				at = at.(map[string]any)[p]
			}
		}
	}
	b, err := json.Marshal(x)
	must(t, err)
	return b
}

// plan is the plan of the sample for an analysis that is stored here.
func plan(t testing.TB, name string, analysis refs.Ref) Plan {
	t.Helper()
	b, err := os.ReadFile(examples + name)
	must(t, err)
	var p Plan
	must(t, fs.Decode(b, &p))
	p.Analysis = analysis
	p.Generator.Params.Groups = []string{"fast", "slow"}
	return p
}

func (l *lab) save(p Plan, base int) refs.Ref {
	l.t.Helper()
	o, err := l.Save(study, me, PlanRequest{l.head("simulation", base), p})
	must(l.t, err)
	return o.Ref
}

func (l *lab) dispatch(plan refs.Ref) string {
	l.t.Helper()
	job, err := l.Dispatch(me, l.head("", 0).RequestID, plan)
	must(l.t, err)
	return job
}

// finish runs a plan to its end and reads the result.
func (l *lab) finish(plan refs.Ref) (refs.Ref, Result) {
	l.t.Helper()
	o, err := l.Run(context.Background(), l.dispatch(plan), plan)
	must(l.t, err)
	r, err := l.Result(o.Ref)
	must(l.t, err)
	return o.Ref, r
}

// arithmetic replaces the processes by a function.
func (l *lab) arithmetic(run func(*setup, stream, int) (Rep, error)) {
	l.run, l.flush = run, func(*os.File) error { return nil }
}

// team computes in Go what the script of the sample computes, so that hundreds of
// replicates need no process. TestReplicate compares the two.
func team(offset float64) func(*setup, stream, int) (Rep, error) {
	return func(x *setup, s stream, rep int) (Rep, error) {
		data := s.world.generate(*x.plan.Seed, s.key, rep)
		inputs, groups := table(data["input.csv"]), map[string]string{}
		for _, r := range table(data["assignment.csv"])[1:] {
			groups[r[0]] = r[1]
		}
		out := Rep{Outcome: Estimated, Flags: []string{}, Terms: []Term{}}
		for c, name := range inputs[0][1:] {
			sums, counts, order := map[string]float64{}, map[string]float64{}, []string{}
			for _, r := range inputs[1:] {
				if r[c+1] == "" {
					continue
				}
				v, err := strconv.ParseFloat(r[c+1], 64)
				if err != nil {
					return out, err
				}
				of, _, _ := strings.Cut(r[0], "-")
				if counts[of] == 0 {
					order = append(order, of)
				}
				sums[of], counts[of] = sums[of]+v, counts[of]+1
			}
			if len(order) == 0 {
				return Rep{Outcome: Failed, Class: "low_quality", Flags: []string{}, Terms: []Term{}}, nil
			}
			m := Term{Term: map[string]string{"y": "fast"}[name], Estimate: offset}
			if m.Term == "" {
				m.Term = name
			}
			v := 0.0
			for i, g := range []string{"fast", "slow"} {
				mean, squares, n := 0.0, 0.0, 0.0
				for _, of := range order {
					if groups[of] == g {
						mean, n = mean+sums[of]/counts[of], n+1
					}
				}
				mean /= n
				for _, of := range order {
					if groups[of] == g {
						squares += (sums[of]/counts[of] - mean) * (sums[of]/counts[of] - mean)
					}
				}
				v += squares / (n - 1) / n
				m.Estimate += mean * float64(1-2*i)
			}
			m.SE = math.Sqrt(v)
			m.CI = [2]float64{m.Estimate - 1.959963984540054*m.SE, m.Estimate + 1.959963984540054*m.SE}
			out.Terms = append(out.Terms, m)
		}
		return out, nil
	}
}

func table(b []byte) [][]string {
	all, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil {
		panic(err)
	}
	return all
}

func contents(t testing.TB, s *Store, r refs.Ref) string {
	t.Helper()
	o, err := s.Resolve(r)
	must(t, err)
	return string(o.Content)
}

func codes(list []design.Note) []string {
	out := []string{}
	for _, n := range list {
		if n.Text == "" {
			out = append(out, "no words")
		}
		out = append(out, strings.TrimSuffix(n.Code+" "+n.Item, " "))
	}
	slices.Sort(out)
	return out
}

// at finds a stream by its key.
func (x *setup) at(key string) stream {
	return x.streams[slices.IndexFunc(x.streams, func(s stream) bool { return s.key == key })]
}

func sum(text string) string { return fs.Hash([]byte(text)) }

func digestOf(v any) string { return fs.Digest(v) }

// longNumber writes a number with that many zeros behind it.
func longNumber(n string, zeros int) json.Number {
	return json.Number(n + strings.Repeat("0", zeros))
}

// support adds files to an analysis.
func (l *lab) support(a *design.Analysis, files ...any) {
	var m struct{ Files []any }
	must(l.t, json.Unmarshal(a.Manifest, &m))
	a.Manifest = edit(l.t, a.Manifest, append(m.Files, files...), "files")
}
