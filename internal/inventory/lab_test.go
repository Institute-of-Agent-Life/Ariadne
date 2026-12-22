package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const samples = "../../examples/s01-details/"

var (
	study = refs.Study{ID: "t01", Synthetic: true}
	me    = refs.Researcher()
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
func equal(t testing.TB, got, want any) {
	t.Helper()
	a, err := json.Marshal(got)
	must(t, err)
	b, err := json.Marshal(want)
	must(t, err)
	if string(a) != string(b) {
		t.Fatalf("got  %s\nwant %s", a, b)
	}
}
func decode[T any](t testing.TB, o refs.Object, err error) T {
	t.Helper()
	must(t, err)
	x, err := refs.Read[T](o)
	must(t, err)
	return x
}

// gate stands in for the packages that decide about runs and permissions.
type gate struct {
	runs     []refs.Ref
	refuse   func(use string, targets []Target) error
	distrust map[string]bool
}

var errRevoked = errors.New("revoked")

func (g *gate) Check(s refs.Study, run, sha string) error {
	for _, r := range g.runs {
		if r.Study == s && r.ID == run && r.SHA256 == sha && !g.distrust[run] {
			return nil
		}
	}
	return errRevoked
}
func (g *gate) Trusted(s refs.Study) ([]refs.Ref, error) {
	out := []refs.Ref{}
	for _, r := range g.runs {
		if g.Check(s, r.ID, r.SHA256) == nil {
			out = append(out, r)
		}
	}
	return out, nil
}

type permit struct{ g *gate }

func (p permit) Check(_ refs.Study, use string, targets []Target) error {
	if p.g.refuse == nil {
		return nil
	}
	return p.g.refuse(use, targets)
}

type lab struct {
	*Store
	*gate
	home string
}

func fresh(t testing.TB) *lab {
	t.Helper()
	home := t.TempDir()
	root, err := os.OpenRoot(home)
	must(t, err)
	t.Cleanup(func() { root.Close() })
	g := &gate{distrust: map[string]bool{}}
	return &lab{&Store{Journal: &refs.Journal{Root: root}, Trust: g, Access: permit{g}}, g, home}
}

func write(t testing.TB, dir string, files map[string]string) string {
	t.Helper()
	for name, text := range files {
		at := filepath.Join(dir, name)
		must(t, os.MkdirAll(filepath.Dir(at), 0700))
		must(t, os.WriteFile(at, []byte(text), 0600))
	}
	return dir
}

func (l *lab) register(t testing.TB, dir string) Inventory {
	t.Helper()
	o, err := l.Register(context.Background(), study, me, Registration{Head: Head{RequestID: "reg-" + filepath.Base(t.Name())}}, dir)
	return decode[Inventory](t, o, err)
}

// written is every byte that the store has written.
func (l *lab) written(t testing.TB) string {
	t.Helper()
	var b strings.Builder
	must(t, filepath.WalkDir(l.home, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			raw, err := os.ReadFile(p)
			must(t, err)
			b.Write(raw)
		}
		return err
	}))
	return b.String()
}

func TestMain(m *testing.M) {
	code := m.Run()
	if archive.dir != "" {
		os.RemoveAll(archive.dir)
	}
	os.Exit(code)
}

// archive holds real runs of the synthetic studies, made once.
var archive struct {
	sync.Once
	dir          string
	base, legacy refs.Ref // compared with their reference
	err          error
}

func run(source, runs string) (refs.Ref, error) {
	line, code, err := baseline.Run(source+"/manifest.json", runs)
	if err != nil || code != 0 {
		return refs.Ref{}, fmt.Errorf("%s: %d %w", line, code, err)
	}
	id := strings.Fields(line)[1]
	v, err := baseline.OpenVerified(filepath.Join(runs, id))
	if err != nil {
		return refs.Ref{}, err
	}
	defer v.Close()
	return refs.Ref{Study: study, Kind: "run", ID: id, SHA256: v.RunSHA256()}, nil
}

// withRuns gives the lab its own copy of the archive. The runs in "bare" were
// never compared.
func withRuns(t testing.TB, l *lab, bare bool) (base, legacy refs.Ref) {
	t.Helper()
	archive.Do(func() {
		a := &archive
		a.dir, a.err = os.MkdirTemp("", "inventory-runs-")
		for name, ref := range map[string]*refs.Ref{"models/base": &a.base, "legacy": &a.legacy} {
			if a.err == nil {
				a.err = os.CopyFS(filepath.Join(a.dir, name), os.DirFS(samples+name))
			}
			if a.err == nil {
				*ref, a.err = run(filepath.Join(a.dir, name), a.dir+"/bare")
			}
		}
		if a.err == nil {
			a.err = os.CopyFS(a.dir+"/runs", os.DirFS(a.dir+"/bare"))
		}
		for _, r := range []refs.Ref{a.base, a.legacy} {
			if a.err == nil {
				a.err = compare(filepath.Join(a.dir, "runs", r.ID))
			}
		}
	})
	must(t, archive.err)
	from := archive.dir + "/runs"
	if bare {
		from = archive.dir + "/bare"
	}
	l.Runs = filepath.Join(t.TempDir(), "runs")
	must(t, os.CopyFS(l.Runs, os.DirFS(from)))
	l.runs = []refs.Ref{archive.base, archive.legacy}
	return archive.base, archive.legacy
}

func compare(run string) error {
	c, err := baseline.Compare(run, io.Discard)
	if err == nil && !c.Reproduced {
		err = fmt.Errorf("not reproduced: %v", c.Gaps)
	}
	return err
}
