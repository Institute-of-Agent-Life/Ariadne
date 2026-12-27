package groupcheck

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust/testdata/app"
)

const (
	root  = "../.."
	files = root + "/examples/p07-app/"
)

var (
	study = app.Study
	me    = refs.Researcher()
)

type edits = map[string]func([]byte) []byte

// set holds the runs that several tests share. The model of "narrow" leaves out one
// group more, and "plain" has no group check.
var set = sync.OnceValues(func() (*app.Set, error) {
	return app.Build(root, map[string]app.Case{
		"main":   {Manifest: "main-r"},
		"python": {Manifest: "python/main-python"},
		"batch2": {Manifest: "batch2/main-r"},
		"narrow": {Manifest: "batch2/main-r", Files: edits{"model.json": app.Swap(`"joint_limit": 4`, `"joint_limit": 3`)}},
		"plain":  {Manifest: "s002"},
	})
})

func TestMain(m *testing.M) {
	for _, tool := range []string{"/usr/bin/python3", "Rscript"} {
		if _, e := exec.LookPath(tool); e != nil {
			println("skipped: the sample needs", tool)
			os.Exit(0)
		}
	}
	code := m.Run()
	if s, _ := set(); s != nil {
		os.RemoveAll(s.Dir)
	}
	os.Exit(code)
}

type lab struct {
	*Store
	t   *testing.T
	set *app.Set
}

func setup(t *testing.T, names ...string) *lab {
	t.Helper()
	s, e := set()
	app.Must(t, e)
	l := &lab{&Store{Runs: t.TempDir(), Workspace: t.TempDir()}, t, s}
	s.Arrive(t, l.Runs, names...)
	d, e := branch.Open(l.Runs, l.Workspace)
	app.Must(t, e)
	work, e := os.OpenRoot(l.Workspace)
	app.Must(t, e)
	t.Cleanup(func() { d.Close(); work.Close() })
	l.Dispatcher, l.Journal = d, &refs.Journal{Root: work, Proposer: d}
	return l
}

func (l *lab) verify(name string) (*Check, error) {
	id := l.set.IDs[name]
	return Verify(l.Runs, l.Workspace, study, id, app.SHA(l.t, l.Runs, id))
}

// tree is anything as it leaves the program.
func tree(t *testing.T, x any) (out any) {
	t.Helper()
	b, e := json.Marshal(x)
	app.Must(t, e)
	app.Must(t, json.Unmarshal(b, &out))
	return out
}

func load(t *testing.T, name string, out any) {
	t.Helper()
	b, e := os.ReadFile(files + name)
	app.Must(t, e)
	app.Must(t, json.Unmarshal(b, out))
}

// equal compares with what the independent checker of the sample found.
func equal(t *testing.T, at string, got, want any) {
	t.Helper()
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok || !slices.Equal(sorted(g), sorted(w)) {
			t.Errorf("%s: got %v, want %v", at, got, want)
			return
		}
		for k := range w {
			equal(t, at+"."+k, g[k], w[k])
		}
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			t.Errorf("%s: got %v, want %v", at, got, want)
			return
		}
		for i := range w {
			equal(t, at, g[i], w[i])
		}
	case float64:
		if g, ok := got.(float64); !ok || math.Abs(g-w) > max(1e-12, 1e-9*math.Abs(w)) {
			t.Errorf("%s: got %v, want %v", at, got, want)
		}
	default:
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", at, got, want)
		}
	}
}

func refusal(t *testing.T, name string, e error, code string, fields ...string) {
	t.Helper()
	var r *Refusal
	if !errors.As(e, &r) || r.Code != code || !slices.Equal(r.Fields, fields) {
		t.Errorf("%s: got %v, want %s %s", name, e, code, strings.Join(fields, ","))
	}
}

// ran archives one more run and returns it.
func ran(t *testing.T, runs string, c app.Case) (id, sha string) {
	t.Helper()
	id, e := app.Archive(root, runs, c)
	app.Must(t, e)
	return id, app.SHA(t, runs, id)
}

// decide makes a decision the way the researcher does: with a preview first.
func (l *lab) decide(request string, r decision.Request) *record.Decision {
	l.t.Helper()
	r.RequestID, r.Study, r.By, r.Reason = request, study, "tester", "合成理由"
	v, e := decision.Examine(l.Dispatcher, r)
	app.Must(l.t, e)
	r.PreviewSHA256 = v.SHA256
	d, e := decision.Decide(l.Dispatcher, r)
	app.Must(l.t, e)
	return d
}

func (l *lab) mainline(run string) *record.Decision {
	l.t.Helper()
	return l.decide("mainline", decision.Request{Kind: record.Mainline, Mainline: &record.Choice{Run: run, Scope: "整支"}})
}
