package explain

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const examples = "../../examples/s01-details/"

var synthetic = refs.Study{ID: "s01", Synthetic: true}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func get[T any](t testing.TB) func(T, error) T {
	return func(x T, err error) T { t.Helper(); must(t, err); return x }
}

// refused checks the code of an error and that its fields name something.
func refused(t testing.TB, err error, code string, fields ...string) {
	t.Helper()
	e, ok := err.(*Error)
	if !ok || e.Code != code {
		t.Fatalf("want %s, got %v", code, err)
	}
	for _, f := range fields {
		if !strings.Contains(strings.Join(e.Fields, "\n"), f) {
			t.Fatalf("%s does not name %s", err, f)
		}
	}
}

type expected struct {
	Models map[string]struct {
		State, Reason, Correction string
		Alternative, Flow         string
		Estimate, SE              *float64
		Absorbed, Remaining       []string
		Rank                      int
		Diffs, Keys               []string
		Ambiguous                 []string `json:"ambiguous_in_sample"`
		Intermediate              int
		Delete                    *struct {
			N      int `json:"n_after"`
			Rank   int
			Change *float64
			State  string
		} `json:"delete_a7"`
		Variation map[string]struct {
			Total, Within, Between, Remaining, Share float64
		}
		Conditional map[string]struct {
			C            []float64
			Estimate, SE float64
			CI           [2]float64
		}
	}
	Flow struct {
		Excluded  []string
		EmptyUnit []string `json:"empty_unit"`
		Overlap   map[string]int
	}
	Support map[string]struct {
		Common     bool      `json:"common_support"`
		References []float64 `json:"references"`
		Supported  []bool    `json:"reference_supported"`
		Gaps       []float64 `json:"gap_positions"`
		Near       [][]int
	}
}

func oracle(t testing.TB) *expected {
	t.Helper()
	out := &expected{}
	must(t, json.Unmarshal(get[[]byte](t)(os.ReadFile(examples+"expected.json")), out))
	return out
}

// near compares with the independent checker.
func near(t testing.TB, what string, got, want float64) {
	t.Helper()
	if !(math.Abs(got-want) <= max(1e-12, 1e-8*math.Abs(want))) {
		t.Fatalf("%s: got %.17g want %.17g", what, got, want)
	}
}

// edit changes a copy of an example before it runs. The digests are renewed.
type edit struct {
	name  string
	files map[string]func(string) string
	add   map[string]string // more inputs
	m     func(*baseline.Manifest)
}

// script changes the first occurrence of each text in the script of an example.
func script(name string, pairs ...string) edit {
	return edit{name: name, files: map[string]func(string) string{"estimate.py": func(s string) string {
		for i := 0; i < len(pairs); i += 2 {
			if !strings.Contains(s, pairs[i]) {
				panic("not in the script: " + pairs[i])
			}
			s = strings.Replace(s, pairs[i], pairs[i+1], 1)
		}
		return s
	}}}
}

var archives = struct {
	sync.Mutex
	dir   string
	made  map[string]string
	count int
}{made: map[string]string{}}

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "explain-")
	if err != nil {
		panic(err)
	}
	archives.dir = dir
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// archive runs an example once and returns the directory of runs and its name.
func archive(t testing.TB, model string, edits ...edit) (string, string) {
	t.Helper()
	archives.Lock()
	defer archives.Unlock()
	name := model
	for _, e := range edits {
		name += "+" + e.name
	}
	runs := filepath.Join(archives.dir, "runs")
	if archives.made[name] == "" {
		archives.made[name] = produce(t, runs, model, edits...)
	}
	return runs, archives.made[name]
}

// produce runs an example, with changes, into a directory of runs.
func produce(t testing.TB, runs, model string, edits ...edit) string {
	t.Helper()
	archives.count++
	src := filepath.Join(archives.dir, fmt.Sprintf("src-%d", archives.count))
	must(t, os.CopyFS(src, os.DirFS(filepath.Join(examples, "models", model))))
	path := filepath.Join(src, "manifest.json")
	var m baseline.Manifest
	must(t, json.Unmarshal(get[[]byte](t)(os.ReadFile(path)), &m))
	for _, e := range edits {
		for file, change := range e.files {
			old := string(get[[]byte](t)(os.ReadFile(filepath.Join(src, file))))
			text := change(old)
			if text == old {
				t.Fatalf("%s changes nothing in %s", e.name, file)
			}
			must(t, os.WriteFile(filepath.Join(src, file), []byte(text), 0600))
		}
		for file, text := range e.add {
			must(t, os.WriteFile(filepath.Join(src, file), []byte(text), 0600))
			m.Files = append(m.Files, baseline.Source{Path: file, Role: "input"})
		}
		if e.m != nil {
			e.m(&m)
		}
	}
	if len(edits) > 0 {
		for i, f := range m.Files {
			m.Files[i].SHA256 = fmt.Sprintf("%x", sha256.Sum256(get[[]byte](t)(os.ReadFile(filepath.Join(src, f.Path)))))
		}
		// The digest does not cover the confirmation itself.
		must(t, os.WriteFile(path, get[[]byte](t)(json.Marshal(m)), 0600))
		m.Confirmation.Digest = get[string](t)(baseline.Digest(path))
		must(t, os.WriteFile(path, get[[]byte](t)(json.Marshal(m)), 0600))
	}
	line, _, err := baseline.Run(path, runs)
	receipt := strings.Fields(line)
	if len(receipt) < 4 {
		t.Fatal(line, err)
	}
	return receipt[len(receipt)-3]
}

// open is a gate that admits everything, and remembers what it was asked.
type open struct{ asked []string }

func (g *open) Archive(study refs.Study, run, sha string) error {
	g.asked = append(g.asked, run+" "+sha)
	return nil
}

func frame(t testing.TB, model string, edits ...edit) *Frame {
	t.Helper()
	runs, id := archive(t, model, edits...)
	s := &Store{Runs: runs, Gate: &open{}}
	return get[*Frame](t)(s.OpenFrame(synthetic, id))
}
func verified(t testing.TB, model string, edits ...edit) *Verification {
	t.Helper()
	return get[*Verification](t)(frame(t, model, edits...).Verify())
}
